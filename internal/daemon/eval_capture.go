package daemon

import (
	"log/slog"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/eval/asof"
	"github.com/nickreck/guild/internal/eval/record"
	"github.com/nickreck/guild/internal/paths"
)

// defaultForecastSettle is how long captures wait for more requests before they run, so a burst of
// ledger entries loads the history once.
const defaultForecastSettle = time.Second

// forecastCapture is the daemon's forecast database and the queue of requests to capture
// forecasts for. The database is nil when it could not be opened: Guild then runs without
// capturing, and the forecast endpoints say why.
type forecastCapture struct {
	store *record.Store
	// err is why store is nil.
	err error

	// settle, now and engineTimeout are the wait before a capture, the clock and how long
	// evalkit may run; tests set them, and zero and nil mean defaultForecastSettle, time.Now and
	// kit.DefaultTimeout.
	settle        time.Duration
	now           func() time.Time
	engineTimeout time.Duration

	mu      sync.Mutex
	pending map[string]bool
	wake    chan struct{}
	loop    sync.WaitGroup
}

func (f *forecastCapture) clock() time.Time {
	if f.now != nil {
		return f.now()
	}
	return time.Now()
}

func (f *forecastCapture) settleTime() time.Duration {
	if f.settle != 0 {
		return f.settle
	}
	return defaultForecastSettle
}

// startForecasts opens the forecast database and starts capturing: every request is queued once,
// which records the cost estimates of closed ones and the first forecasts of open ones. A database
// that cannot be opened is logged and leaves capture off.
func (s *Server) startForecasts() {
	f := &s.forecasts
	f.store, f.err = record.Open(paths.EvalDB())
	if f.err != nil {
		slog.Warn("forecasts: the forecast database could not be opened; forecasts are not captured", "err", f.err)
		return
	}
	f.wake = make(chan struct{}, 1)
	f.loop.Add(1)
	go s.forecastLoop()
	works, err := s.store.ListWork(true)
	if err != nil {
		slog.Warn("forecasts: listing requests to capture", "err", err)
		return
	}
	for _, w := range works {
		s.captureForecastsSoon(w.ID)
	}
}

// captureForecastsSoon asks for the request's forecasts to be captured shortly. Requests that come
// close together are captured together. It never blocks, and does nothing without a database.
func (s *Server) captureForecastsSoon(workID string) {
	f := &s.forecasts
	if f.store == nil {
		return
	}
	f.mu.Lock()
	if f.pending == nil {
		f.pending = map[string]bool{}
	}
	f.pending[workID] = true
	f.mu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default: // a capture is already requested
	}
}

// forecastLoop captures the queued requests' forecasts until the daemon quits.
func (s *Server) forecastLoop() {
	defer s.forecasts.loop.Done()
	for {
		select {
		case <-s.quit:
			return
		case <-s.forecasts.wake:
		}
		select {
		case <-s.quit:
			return
		case <-time.After(s.forecasts.settleTime()):
		}
		s.captureForecasts(s.forecasts.take())
	}
}

// take empties the queue.
func (f *forecastCapture) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]string, 0, len(f.pending))
	for id := range f.pending {
		ids = append(ids, id)
	}
	clear(f.pending)
	return ids
}

// captureForecasts records the forecasts of each request as the history stands now.
func (s *Server) captureForecasts(ids []string) {
	src, err := asof.Load(s.store)
	if err != nil {
		slog.Warn("forecasts: reading the history", "err", err)
		return
	}
	now := s.forecasts.clock()
	for _, id := range ids {
		select {
		case <-s.quit:
			return
		default:
		}
		if _, err := eval.Capture(src, s.forecasts.store, id, now); err != nil {
			slog.Warn("forecasts: capturing", "work", id, "err", err)
		}
	}
}

// wait blocks until the capture loop has ended; the daemon's quit channel must be closed first.
func (f *forecastCapture) wait() { f.loop.Wait() }

// close closes the forecast database, if there is one.
func (f *forecastCapture) close() {
	if f.store != nil {
		_ = f.store.Close()
	}
}
