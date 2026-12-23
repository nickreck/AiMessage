package cloud

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nickreck/guild/internal/cloud/ghauth"
	"github.com/nickreck/guild/internal/cloud/wire"
)

// LiveWindow is how recently a machine must have reported to count as live.
const LiveWindow = 10 * time.Minute

// recentWindow is how recently a machine must have reported to count in the versions, agents,
// audiences and projects of the summary.
const recentWindow = 30 * 24 * time.Hour

// The UTC days the active counts cover, today included.
const (
	activeWeekDays  = 7
	activeMonthDays = 30
)

// dayLayout is a telemetry_days day.
const dayLayout = "2006-01-02"

// maxAdminUsers is the most accounts GET /v1/admin/users lists.
const maxAdminUsers = 500

// putTelemetry stores t as the machine's latest report from the account u, and the UTC day of
// now as one the machine reported on.
func (s *store) putTelemetry(ctx context.Context, u ghauth.User, t wire.Telemetry, now time.Time) error {
	if t.Agents == nil {
		t.Agents = []string{}
	}
	if t.CostByTool == nil {
		t.CostByTool = map[string]int64{}
	}
	agents, err := json.Marshal(t.Agents)
	if err != nil {
		return fmt.Errorf("telemetry agents: %w", err)
	}
	costs, err := json.Marshal(t.CostByTool)
	if err != nil {
		return fmt.Errorf("telemetry costs: %w", err)
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `REPLACE INTO telemetry (machine_id, owner_id, login, received_at, app_version,
				os_version, arch, audience, agents, projects, synced_projects, open_commissions, open_sessions, month,
				cost_micros, cost_by_tool)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			t.MachineID, u.ID, u.Login, nanos(now), t.AppVersion, t.OSVersion, t.Arch, t.Audience, string(agents),
			t.Projects, t.SyncedProjects, t.OpenCommissions, t.OpenSessions, t.Month, t.CostMicros, string(costs))
		if err != nil {
			return fmt.Errorf("saving the report: %w", err)
		}
		_, err = tx.ExecContext(ctx, `REPLACE INTO telemetry_days (day, machine_id, owner_id, app_version) VALUES (?, ?, ?, ?)`,
			now.UTC().Format(dayLayout), t.MachineID, u.ID, t.AppVersion)
		if err != nil {
			return fmt.Errorf("saving the report's day: %w", err)
		}
		return nil
	})
}

// daysBack is the UTC day n days before now's.
func daysBack(now time.Time, n int) string { return now.UTC().AddDate(0, 0, -n).Format(dayLayout) }

// adminSummary totals every machine's latest report as of now.
func (s *store) adminSummary(ctx context.Context, now time.Time) (wire.AdminSummary, error) {
	now = stamp(now)
	month := now.Format(wire.MonthLayout)
	recent := nanos(now.Add(-recentWindow))
	sum := wire.AdminSummary{AsOf: now, CostMonth: wire.CostMonth{Month: month}}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT COUNT(DISTINCT owner_id), COUNT(*),
				COUNT(DISTINCT CASE WHEN received_at >= :live THEN owner_id END),
				COUNT(CASE WHEN received_at >= :live THEN 1 END),
				COALESCE(SUM(CASE WHEN received_at >= :recent THEN projects END), 0),
				COALESCE(SUM(CASE WHEN received_at >= :recent THEN synced_projects END), 0),
				COALESCE(SUM(CASE WHEN month = :month THEN cost_micros END), 0)
			FROM telemetry`,
			sql.Named("live", nanos(now.Add(-LiveWindow))), sql.Named("recent", recent), sql.Named("month", month)).
			Scan(&sum.Users, &sum.Machines, &sum.LiveUsers, &sum.LiveMachines, &sum.Projects, &sum.SyncedProjects,
				&sum.CostMonth.Micros)
		if err != nil {
			return fmt.Errorf("totals: %w", err)
		}
		err = tx.QueryRowContext(ctx, `SELECT COUNT(DISTINCT CASE WHEN day >= ? THEN owner_id END), COUNT(DISTINCT owner_id)
			FROM telemetry_days WHERE day >= ?`, daysBack(now, activeWeekDays-1), daysBack(now, activeMonthDays-1)).
			Scan(&sum.Active7d, &sum.Active30d)
		if err != nil {
			return fmt.Errorf("active accounts: %w", err)
		}
		if sum.Versions, err = queryAll(ctx, tx, func(r *sql.Rows, v *wire.VersionCount) error {
			return r.Scan(&v.Version, &v.Machines)
		}, `SELECT app_version, COUNT(*) AS n FROM telemetry WHERE received_at >= ?
			GROUP BY app_version ORDER BY n DESC, app_version`, recent); err != nil {
			return fmt.Errorf("versions: %w", err)
		}
		if sum.Audiences, err = queryAll(ctx, tx, func(r *sql.Rows, v *wire.AudienceCount) error {
			return r.Scan(&v.Audience, &v.Machines)
		}, `SELECT audience, COUNT(*) AS n FROM telemetry WHERE received_at >= ?
			GROUP BY audience ORDER BY n DESC, audience`, recent); err != nil {
			return fmt.Errorf("audiences: %w", err)
		}
		if sum.Agents, err = queryAll(ctx, tx, func(r *sql.Rows, v *wire.AgentCount) error {
			return r.Scan(&v.Agent, &v.Machines)
		}, `SELECT a.value, COUNT(DISTINCT t.machine_id) AS n FROM telemetry t, json_each(t.agents) a
			WHERE t.received_at >= ? GROUP BY a.value ORDER BY n DESC, a.value`, recent); err != nil {
			return fmt.Errorf("agents: %w", err)
		}
		if sum.CostMonth.ByTool, err = monthCostByTool(ctx, tx, month); err != nil {
			return fmt.Errorf("cost by tool: %w", err)
		}
		if sum.DailyActive, err = dailyActive(ctx, tx, now); err != nil {
			return fmt.Errorf("daily active: %w", err)
		}
		return nil
	})
	return sum, err
}

// monthCostByTool totals the cost per tool of the reports for month.
func monthCostByTool(ctx context.Context, q querier, month string) (map[string]int64, error) {
	type toolCost struct {
		tool   string
		micros int64
	}
	costs, err := queryAll(ctx, q, func(r *sql.Rows, c *toolCost) error { return r.Scan(&c.tool, &c.micros) },
		`SELECT c.key, SUM(c.value) FROM telemetry t, json_each(t.cost_by_tool) c WHERE t.month = ? GROUP BY c.key`, month)
	if err != nil {
		return nil, err
	}
	byTool := make(map[string]int64, len(costs))
	for _, c := range costs {
		byTool[c.tool] = c.micros
	}
	return byTool, nil
}

// dailyActive is the accounts that reported on each of the activeMonthDays UTC days up to now's,
// oldest first, with a zero for a day nobody reported on.
func dailyActive(ctx context.Context, q querier, now time.Time) ([]wire.DayCount, error) {
	days, err := queryAll(ctx, q, func(r *sql.Rows, d *wire.DayCount) error { return r.Scan(&d.Day, &d.Users) },
		`SELECT day, COUNT(DISTINCT owner_id) FROM telemetry_days WHERE day >= ? GROUP BY day`,
		daysBack(now, activeMonthDays-1))
	if err != nil {
		return nil, err
	}
	users := make(map[string]int, len(days))
	for _, d := range days {
		users[d.Day] = d.Users
	}
	out := make([]wire.DayCount, activeMonthDays)
	for i := range out {
		day := daysBack(now, activeMonthDays-1-i)
		out[i] = wire.DayCount{Day: day, Users: users[day]}
	}
	return out, nil
}

// adminUsers lists up to limit accounts that reported, the latest first, with their spend in the
// UTC month of now.
func (s *store) adminUsers(ctx context.Context, now time.Time, limit int) ([]wire.AdminUser, error) {
	// With one max() in the query, SQLite takes login and app_version from the row that has it:
	// the account's latest report.
	return queryAll(ctx, s.db, func(r *sql.Rows, u *wire.AdminUser) error {
		var seen int64
		if err := r.Scan(&u.Login, &u.AppVersion, &seen, &u.Machines, &u.Projects, &u.CostMonthMicros); err != nil {
			return err
		}
		u.LastSeen = fromNanos(seen)
		return nil
	}, `SELECT login, app_version, MAX(received_at) AS seen, COUNT(*), SUM(projects),
			SUM(CASE WHEN month = ? THEN cost_micros ELSE 0 END)
		FROM telemetry GROUP BY owner_id ORDER BY seen DESC, owner_id LIMIT ?`,
		now.UTC().Format(wire.MonthLayout), limit)
}

// queryAll returns every row the query reads through q, each read by scan.
func queryAll[T any](ctx context.Context, q querier, scan func(*sql.Rows, *T) error, query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
