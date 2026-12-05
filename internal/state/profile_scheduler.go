package state

import "time"

// StartProfileScheduler runs a background timer that checks for remote profiles
// whose UpdateMinutes interval has elapsed. Duplicate calls are ignored.
func (s *AppState) StartProfileScheduler() {
	if s.preview {
		return
	}
	s.mu.Lock()
	if s.schedulerStop != nil {
		s.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	s.schedulerStop = stop
	s.schedulerDone = done
	s.mu.Unlock()

	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-ticker.C:
				s.CheckDueProfileUpdates(now)
				s.CheckDueCoreGC(now)
			}
		}
	}()
}

func (s *AppState) stopProfileScheduler() {
	s.mu.Lock()
	stop := s.schedulerStop
	done := s.schedulerDone
	s.schedulerStop = nil
	s.schedulerDone = nil
	s.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
}

// CheckDueProfileUpdates triggers non-concurrent downloads for any remote profile
// whose configured UpdateMinutes interval has elapsed by now.
func (s *AppState) CheckDueProfileUpdates(now time.Time) int {
	cfg := s.Store.Config()
	started := 0
	for _, p := range cfg.Profiles {
		if p.Type != "remote" || p.URL == "" || p.UpdateMinutes <= 0 {
			continue
		}
		interval := time.Duration(p.UpdateMinutes) * time.Minute
		if !p.UpdatedAt.IsZero() && now.Sub(p.UpdatedAt) < interval {
			continue
		}
		if s.downloadProfileAsync(p.URL, p.Name, p.ID, true) {
			started++
		}
	}
	return started
}
