package download

// Suspend pauses active transfers before the OS freezes the process.
// Close resumable exchanges so returning to the app does not have to
// wait for a stale socket to time out. Preserve other connections.
func (m *Manager) Suspend() {
	var interrupts []func()
	m.mu.Lock()
	for _, j := range m.jobs {
		if j.running && !j.asking && j.it.State == StateInProgress && j.stop == stopNone {
			j.suspended, j.paused = true, true
			j.it.State, j.it.Speed = StatePaused, 0
			if j.interrupt != nil {
				interrupts = append(interrupts, j.interrupt)
			}
		}
	}
	m.mu.Unlock()
	for _, abort := range interrupts {
		abort()
	}
	m.changed()
	m.saveNow()
}

// Wake resumes only the transfers that Suspend paused.
func (m *Manager) Wake() {
	changed := false
	m.mu.Lock()
	for _, j := range m.jobs {
		if !j.suspended {
			continue
		}
		j.suspended = false
		if !j.running || !j.paused || j.stop != stopNone {
			continue
		}
		j.paused = false
		j.it.State = StateInProgress
		if j.resumeCh != nil {
			close(j.resumeCh)
			j.resumeCh = nil
		}
		changed = true
	}
	m.mu.Unlock()
	if changed {
		m.notify()
	}
}
