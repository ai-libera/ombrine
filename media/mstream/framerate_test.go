package mstream

import (
	"testing"
	"time"

	"browser/media/codec/video"
)

type frameCounter int

func (n *frameCounter) OnFrame(*video.Frame, time.Time) { (*n)++ }

func TestSharedFrameRate(t *testing.T) {
	for _, tc := range []struct {
		name string
		fps  float64
		want int
	}{
		{"quarter", 0.25, 2},
		{"half", 0.5, 4},
		{"normal", 10, 80},
		{"tiny", 1e-30, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sel, oe := SelectSettings(chromiumFakeDevices, Video, Constraints{})
			if oe != nil {
				t.Fatal(oe)
			}
			src := &selSource{kind: Video, sel: sel}
			full := NewTrack(src)
			defer full.Stop()
			slow := full.Clone()
			defer slow.Stop()
			var all, limited frameCounter
			full.AddVideoSink(&all)
			slow.AddVideoSink(&limited)
			c := Constraints{Basic: ConstraintSet{"frameRate": {Max: Num(tc.fps)}}}
			if err := slow.ApplyConstraints(c); err != nil {
				t.Fatal(err)
			}
			if got := slow.Settings().FrameRate; got != tc.fps {
				t.Fatalf("frameRate = %g, want %g", got, tc.fps)
			}
			f := video.NewI420(640, 480)
			start := time.Unix(100, 0)
			for i := 0; i < 160; i++ {
				src.DeliverVideo(f, start.Add(time.Duration(i)*50*time.Millisecond))
			}
			if all != 160 || int(limited) != tc.want {
				t.Errorf("full and capped tracks got %d and %d frames, want 160 and %d", all, limited, tc.want)
			}
			src.DeliverVideo(f, start.Add(8*time.Second))
			// An uncapped frame ends the previous schedule, even if the
			// same cap is reapplied before its next deadline.
			native := Constraints{Basic: ConstraintSet{"frameRate": {ExactNum: Num(sel.Format.FPS)}}}
			if err := slow.ApplyConstraints(native); err != nil {
				t.Fatal(err)
			}
			src.DeliverVideo(f, start.Add(8050*time.Millisecond))
			if err := slow.ApplyConstraints(c); err != nil {
				t.Fatal(err)
			}
			before := limited
			src.DeliverVideo(f, start.Add(8100*time.Millisecond))
			if limited != before+1 {
				t.Error("reapplied cap retained a stale deadline")
			}
		})
	}
}

func TestFrameRateScheduleReset(t *testing.T) {
	start := time.Unix(100, 0)
	for _, tc := range []struct {
		name string
		fps  float64
		at   time.Duration
	}{
		{"faster", 10, 50 * time.Millisecond},
		{"backward", 0.25, -3 * time.Second},
		{"gap", 0.25, 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v trackVideo
			if !v.keep(start, 0.25) || !v.keep(start.Add(tc.at), tc.fps) {
				t.Fatal("first frame after reset dropped")
			}
		})
	}
}
