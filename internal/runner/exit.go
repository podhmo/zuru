package runner

import "sync"

type exitObservation struct {
	code   int
	spanID string
	task   string
}

type exitScope struct {
	mu       sync.Mutex
	observed bool
	obs      exitObservation
}

func (st *exitScope) note(obs exitObservation) {
	st.mu.Lock()
	if !st.observed {
		st.observed = true
		st.obs = obs
	}
	st.mu.Unlock()
}

func (st *exitScope) request() (exitObservation, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.obs, st.observed
}

func (r *Runner) beginExitScope() *exitScope {
	st := &exitScope{}
	r.exitMu.Lock()
	r.exitScope = st
	r.exitMu.Unlock()
	return st
}

func (r *Runner) endExitScope(st *exitScope) {
	r.exitMu.Lock()
	if r.exitScope == st {
		r.exitScope = nil
	}
	r.exitMu.Unlock()
}

func (r *Runner) currentExitScope() *exitScope {
	r.exitMu.Lock()
	defer r.exitMu.Unlock()
	return r.exitScope
}

func (r *Runner) noteExitRequest(code int, spanID, task string) {
	if st := r.currentExitScope(); st != nil {
		st.note(exitObservation{code: code, spanID: spanID, task: task})
	}
}
