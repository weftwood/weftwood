package jobs

import (
	"context"
	"fmt"
	"time"
)

// Schedule says when a repeating job is due. Next returns the first time after
// t. It must depend only on t, so that all processes agree.
type Schedule interface {
	Next(t time.Time) time.Time
}

type every time.Duration

// Every is due at each multiple of d since the zero time, so Every(time.Hour)
// is due on the hour. It panics if d is under a second.
func Every(d time.Duration) Schedule {
	if d < time.Second {
		panic("jobs: Every needs at least one second")
	}
	return every(d)
}

func (e every) Next(t time.Time) time.Time {
	return t.Truncate(time.Duration(e)).Add(time.Duration(e))
}

type daily struct {
	hour, minute int
	location     *time.Location
}

// Daily is due once a day at a local time. On a day when clocks skip that
// time, the job runs shifted by the change. It panics on an invalid time.
func Daily(hour, minute int, location *time.Location) Schedule {
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 || location == nil {
		panic(fmt.Sprintf("jobs: invalid daily time %d:%02d", hour, minute))
	}
	return daily{hour, minute, location}
}

func (d daily) Next(t time.Time) time.Time {
	local := t.In(d.location)
	for day := 0; ; day++ {
		next := time.Date(local.Year(), local.Month(), local.Day()+day, d.hour, d.minute, 0, 0, d.location)
		if next.After(t) {
			return next
		}
	}
}

type weekly struct {
	day      time.Weekday
	hour     int
	minute   int
	location *time.Location
}

// Weekly is due once a week on day at a local time. On a day when clocks skip
// that time, the job runs shifted by the change. It panics on an invalid weekday,
// time, or nil location.
func Weekly(day time.Weekday, hour, minute int, location *time.Location) Schedule {
	if day < time.Sunday || day > time.Saturday {
		panic(fmt.Sprintf("jobs: invalid weekly weekday %d", int(day)))
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 || location == nil {
		panic(fmt.Sprintf("jobs: invalid weekly time %v %d:%02d", day, hour, minute))
	}
	return weekly{day, hour, minute, location}
}

func (w weekly) Next(t time.Time) time.Time {
	local := t.In(w.location)
	offset := (int(w.day) - int(local.Weekday()) + 7) % 7
	for week := 0; ; week++ {
		next := time.Date(local.Year(), local.Month(), local.Day()+offset+week*7, w.hour, w.minute, 0, 0, w.location)
		if next.After(t) {
			return next
		}
	}
}

type monthly struct {
	day      int
	hour     int
	minute   int
	location *time.Location
}

// Monthly is due once a month on day (1 through 31) at a local time. In months
// with fewer days, it runs on the last day of the month. On a day when clocks
// skip that time, the job runs shifted by the change. It panics on an invalid
// day, time, or nil location.
func Monthly(day, hour, minute int, location *time.Location) Schedule {
	if day < 1 || day > 31 || hour < 0 || hour > 23 || minute < 0 || minute > 59 || location == nil {
		panic(fmt.Sprintf("jobs: invalid monthly time day %d %d:%02d", day, hour, minute))
	}
	return monthly{day, hour, minute, location}
}

func (m monthly) Next(t time.Time) time.Time {
	local := t.In(m.location)
	for add := 0; ; add++ {
		total := int(local.Month()) - 1 + add
		year := local.Year() + total/12
		month := time.Month(total%12 + 1)
		lastDay := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
		d := min(m.day, lastDay)
		next := time.Date(year, month, d, m.hour, m.minute, 0, 0, m.location)
		if next.After(t) {
			return next
		}
	}
}

type scheduled struct {
	kind string
	when Schedule
	args []byte
}

const scheduleKey = "weft:schedule"

// runSchedules enqueues the jobs that are due. The conditional update lets one
// process win each time, in the same transaction that stores the job.
func (q *Queue) runSchedules(ctx context.Context) error {
	var now int64
	if err := q.db.QueryRowContext(ctx, q.opts.Dialect.sql("SELECT NOW")).Scan(&now); err != nil {
		return err
	}
	stored := make(map[string]int64)
	rows, err := q.db.QueryContext(ctx, "SELECT kind, next_at FROM weft_job_schedules")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var next int64
		if err := rows.Scan(&kind, &next); err != nil {
			return err
		}
		stored[kind] = next
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()

	for _, s := range q.schedules {
		next := s.when.Next(time.UnixMilli(now)).UnixMilli()
		old, exists := stored[s.kind]
		switch {
		case !exists:
			_, err = q.exec(ctx, q.db, `INSERT INTO weft_job_schedules (kind, next_at) VALUES (?, ?) ON CONFLICT DO NOTHING`, s.kind, next)
		case old <= now:
			err = q.fire(ctx, s, old, next)
		case next < old:
			// The app now uses a more frequent schedule.
			_, err = q.exec(ctx, q.db, `UPDATE weft_job_schedules SET next_at = ? WHERE kind = ? AND next_at = ?`, next, s.kind, old)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", s.kind, err)
		}
	}
	return nil
}

func (q *Queue) fire(ctx context.Context, s scheduled, old, next int64) error {
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	n, err := q.exec(ctx, tx, `UPDATE weft_job_schedules SET next_at = ? WHERE kind = ? AND next_at = ?`, next, s.kind, old)
	if err != nil || n == 0 {
		return err
	}
	if _, err := q.insert(ctx, tx, s.kind, s.args, enqueueOptions{unique: scheduleKey}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	q.Wake()
	return nil
}
