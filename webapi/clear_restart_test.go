package webapi

import "testing"

func TestClearWorkerRestartFence(t *testing.T) {
	r := NewSWRegistry(SWConfig{})
	defer r.Close()
	v := &swVersion{reg: &swRegistration{key: SWKey{Origin: "https://example.test"}}}
	v.worker = &swWorker{}
	r.StopOrigin(v.reg.key.Origin)
	if _, err := r.startWorker(v, false); err != errSWStopped {
		t.Fatalf("worker started during clearing: %v", err)
	}
	r.ResumeOrigin(v.reg.key.Origin)
	v.reg.removed = true
	if _, err := r.startWorker(v, false); err != errSWStopped {
		t.Fatalf("removed worker restarted after clearing: %v", err)
	}
}
