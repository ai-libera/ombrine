//go:build linux

package wayland

import (
	"testing"

	"browser/platform/internal/ptypes"
)

func TestFakeWheelPreciseAndPhase(t *testing.T) {
	s := newFakeServer(t, nil)
	win := openFake(t, s, 80, 60)
	ptr := s.object("wl_pointer")
	surf := s.surf()
	s.send(newMsg(ptr, 0).u32(s.nextSerial()).u32(surf).fixed(20).fixed(20))
	waitEvent(t, win, "enter", func(e ptypes.Event) bool {
		m, ok := e.(ptypes.MouseEvent)
		return ok && m.Kind == ptypes.MouseEnter
	})

	nextWheel := func(label string) ptypes.WheelEvent {
		t.Helper()
		return waitEvent(t, win, label, func(e ptypes.Event) bool {
			_, ok := e.(ptypes.WheelEvent)
			return ok
		}).(ptypes.WheelEvent)
	}

	// Finger touchpad scroll: Precise=true, Phase=WheelPhaseChanged.
	s.send(newMsg(ptr, 6).u32(axisSourceFinger))
	s.send(newMsg(ptr, 4).u32(1).u32(axisVertical).fixed(12.5))
	s.send(newMsg(ptr, 5))
	if w := nextWheel("finger"); !w.Precise || w.Phase != ptypes.WheelPhaseChanged || w.DY != 12.5 {
		t.Fatalf("finger wheel = %+v, want Precise=true Phase=Changed DY=12.5", w)
	}

	// Finger scroll ending with axis_stop: Precise=true, Phase=WheelPhaseEnded.
	s.send(newMsg(ptr, 6).u32(axisSourceFinger))
	s.send(newMsg(ptr, 4).u32(2).u32(axisVertical).fixed(2.0))
	s.send(newMsg(ptr, 7).u32(2).u32(axisVertical))
	s.send(newMsg(ptr, 5))
	if w := nextWheel("finger-stop"); !w.Precise || w.Phase != ptypes.WheelPhaseEnded || w.DY != 2.0 {
		t.Fatalf("finger stop wheel = %+v, want Precise=true Phase=Ended DY=2.0", w)
	}

	// Continuous axis source (e.g. TrackPoint): Precise=true.
	s.send(newMsg(ptr, 6).u32(axisSourceContinuous))
	s.send(newMsg(ptr, 4).u32(3).u32(axisVertical).fixed(8.0))
	s.send(newMsg(ptr, 5))
	if w := nextWheel("continuous"); !w.Precise || w.Phase != ptypes.WheelPhaseNone || w.DY != 8.0 {
		t.Fatalf("continuous wheel = %+v, want Precise=true Phase=None DY=8.0", w)
	}

	// Classic mouse wheel via axis_value120: Precise=false, Phase=WheelPhaseNone.
	s.send(newMsg(ptr, 6).u32(axisSourceWheel))
	s.send(newMsg(ptr, 9).u32(axisVertical).i32(120))
	s.send(newMsg(ptr, 5))
	if w := nextWheel("wheel-v120"); w.Precise || w.Phase != ptypes.WheelPhaseNone || w.DY != wheelStep {
		t.Fatalf("wheel v120 = %+v, want Precise=false Phase=None DY=%v", w, wheelStep)
	}
}
