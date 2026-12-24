package daemon

import (
	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/cloudapi/wire"
)

// EstimateRecords are this Mac's cost records, as the work service builds them, for the cloud
// agent to send.
func (l cloudLocal) EstimateRecords() ([]wire.PieceRecord, []wire.CommissionRecord, error) {
	return l.s.workSvc().EstimateRecords()
}

// cloudForecast is the estimate model the cloud agent last got from the cloud; ok is false while
// there is no agent or it holds none, and the work service then estimates with the shipped
// defaults.
func (s *Server) cloudForecast() (forecast.Models, bool) {
	if a := s.forecastAgent.Load(); a != nil {
		return a.EstimateModel()
	}
	return forecast.DefaultModels(), false
}
