package webaudio

import "testing"

func TestDelayCapacityCoversRenderGrowth(t *testing.T) {
	ctx, err := NewOfflineContext(1, Quantum, 48000, nil)
	if err != nil {
		t.Fatal(err)
	}
	const seconds = 0.01
	n, err := ctx.NewDelay(seconds)
	if err != nil {
		t.Fatal(err)
	}
	d := n.proc.(*delay)
	var in Bus
	in.zero(MaxChannels)
	d.write(&in)
	if len(d.ring) != MaxChannels {
		t.Fatalf("grew to %d channels", len(d.ring))
	}
	if got, want := ctx.DelayCapacityBytes(seconds), int64(len(d.ring)*len(d.ring[0])*4); got != want {
		t.Fatalf("reserved %d for %d bytes of rings", got, want)
	}
	if got := ctx.DelayCapacityBytes(179); got > MaxBufferSamples*4 || got < MaxBufferSamples*3 {
		t.Fatalf("long delay reservation = %d", got)
	}
}
