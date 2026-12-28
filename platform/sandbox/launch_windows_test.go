//go:build windows && !nogpu

package sandbox

import (
	"strings"
	"testing"
)

// A GPU process keeps win32k and dynamic code (D3D11 and its drivers);
// every other one has both off.
func TestLaunchGPULockSteps(t *testing.T) {
	plain := launch(t, ReadFonts)
	if d := plain.Strength().Detail; !strings.Contains(d, "win32k") || !strings.Contains(d, "nodyncode") {
		t.Fatalf("strict process without win32k/dynamic-code lock-down: %s", d)
	}
	gpu := launch(t, ReadFonts|GPU)
	if d := gpu.Strength().Detail; strings.Contains(d, "win32k") || strings.Contains(d, "nodyncode") {
		t.Fatalf("GPU process locked out of win32k or dynamic code: %s", d)
	}
	if got := ask(t, gpu, []byte("echo:gpu")); string(got) != "gpu" {
		t.Fatalf("echo: %q", got)
	}
}
