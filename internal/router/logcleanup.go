package router

import (
	"context"
	"log"
	"time"

	"sprouter/internal/db"
)

type LogCleaner struct {
	DB     *db.DB
	stopCh chan struct{}
	wakeCh chan struct{}
}

func NewLogCleaner(database *db.DB) *LogCleaner {
	return &LogCleaner{
		DB:     database,
		stopCh: make(chan struct{}),
		wakeCh: make(chan struct{}, 1),
	}
}

func (c *LogCleaner) Start(ctx context.Context) {
	go func() {
		_, _, _ = c.RunOnce()
		for {
			tick := 60 * time.Second
			if settings, err := c.DB.GetSettings(); err == nil && settings.LogRetentionSec > 0 {
				half := time.Duration(settings.LogRetentionSec/2) * time.Second
				if half < 10*time.Second {
					half = 10 * time.Second
				}
				if half < tick {
					tick = half
				}
			}

			timer := time.NewTimer(tick)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-c.stopCh:
				timer.Stop()
				return
			case <-c.wakeCh:
				timer.Stop()
				_, _, _ = c.RunOnce()
				continue
			case <-timer.C:
				_, _, _ = c.RunOnce()
			}
		}
	}()
}

func (c *LogCleaner) RunOnce() (int64, int64, error) {
	_ = c.DB.PurgeExpiredSessions()
	settings, err := c.DB.GetSettings()
	if err != nil {
		return 0, 0, err
	}
	if settings.LogRetentionSec <= 0 {
		return 0, 0, nil
	}
	ev, logs, err := c.DB.PurgeOldLogsAndEvents(settings.LogRetentionSec)
	if err != nil {
		log.Printf("[log-cleanup] error purging logs/events: %v", err)
		return 0, 0, err
	}
	if ev > 0 || logs > 0 {
		log.Printf("[log-cleanup] purged %d failover/health event(s) and %d request log(s) older than %ds", ev, logs, settings.LogRetentionSec)
	}
	return ev, logs, nil
}

func (c *LogCleaner) NotifyConfigChanged() {
	select {
	case c.wakeCh <- struct{}{}:
	default:
	}
}

func (c *LogCleaner) Stop() {
	close(c.stopCh)
}
