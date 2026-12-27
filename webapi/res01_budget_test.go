package webapi

import (
	"strings"
	"sync"
	"testing"
	"time"

	"browser/dom"
	"browser/media/webcodecs"
)

type queuedMinHost struct {
	minHost
	mu    sync.Mutex
	tasks []func()
}

func (h *queuedMinHost) PostTask(_ string, fn func()) {
	h.mu.Lock()
	h.tasks = append(h.tasks, fn)
	h.mu.Unlock()
}

func (h *queuedMinHost) drain() int {
	h.mu.Lock()
	ts := h.tasks
	h.tasks = nil
	h.mu.Unlock()
	for _, fn := range ts {
		fn()
	}
	return len(ts)
}

func newSecureWebCodecsWindow(t *testing.T, budget int64) (*Window, *queuedMinHost) {
	t.Helper()
	doc := dom.NewDocument()
	doc.URL = "https://example.test/"
	h := &queuedMinHost{minHost: minHost{doc: doc, now: time.Now()}}
	w := NewWindow(h, Options{})
	t.Cleanup(w.Close)
	w.netBudget().limit = budget
	return w, h
}

// RES-01 / MEDIA-02: codec descriptions in VideoDecoderConfig and
// AudioDecoderConfig are charged to the page's memory budget.
func TestRes01WebCodecsDescriptionCharged(t *testing.T) {
	w, _ := newSecureWebCodecsWindow(t, 4<<20)
	nb := w.netBudget()

	// Allocate a 1 MiB buffer and pass it as description to VideoDecoder.configure().
	// With a 4 MiB page budget, 5 retained decoders with 1 MiB descriptions must hit QuotaExceededError.
	res, err := w.Eval(`(() => {
		const desc = new Uint8Array(1024 * 1024);
		const decs = [];
		let errName = '';
		for (let i = 0; i < 6; i++) {
			const d = new VideoDecoder({ output() {}, error() {} });
			decs.push(d);
			try {
				d.configure({ codec: 'vp8', description: desc });
			} catch (e) {
				errName = e.name;
				break;
			}
		}
		return errName + ':' + decs.length;
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	got := w.toStr(res)
	nb.mu.Lock()
	held := nb.held
	nb.mu.Unlock()
	if !strings.HasPrefix(got, "QuotaExceededError:") {
		t.Fatalf("VideoDecoder description loop = %q, want QuotaExceededError (held=%d)", got, held)
	}
	if held < 1<<20 {
		t.Fatalf("expected page budget to hold description bytes, got held=%d", held)
	}
}

// RES-01 / MEDIA-02: stream-fed ImageDecoder data is charged to the page's
// memory budget and released on close/failure.
func TestRes01ImageDecoderStreamCharged(t *testing.T) {
	w, h := newSecureWebCodecsWindow(t, 4<<20)
	nb := w.netBudget()

	// Stream 6 x 1 MiB chunks into an ImageDecoder under a 4 MiB page budget:
	// it must fail with QuotaExceededError and release the charged bytes.
	_, err := w.Eval(`(() => {
		window._done = '';
		let count = 0;
		const stream = new ReadableStream({
			pull(ctrl) {
				if (count++ < 6) {
					ctrl.enqueue(new Uint8Array(1024 * 1024));
				} else {
					ctrl.close();
				}
			}
		});
		const dec = new ImageDecoder({ data: stream, type: 'image/png' });
		dec.completed.then(
			() => { window._done = 'ok'; },
			(e) => { window._done = 'err:' + e.name; }
		);
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.drain()
		w.PerformMicrotaskCheckpoint()
		v, _ := w.Eval(`window._done`)
		if s := w.toStr(v); s != "" {
			if s != "err:QuotaExceededError" {
				t.Fatalf("stream ImageDecoder ended with %q, want err:QuotaExceededError", s)
			}
			// After fail(), streamCharge must have been released.
			nb.mu.Lock()
			held := nb.held
			nb.mu.Unlock()
			if held != 0 {
				t.Fatalf("stream ImageDecoder leaked %d charged bytes after fail()", held)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for stream ImageDecoder to fail")
}

// RES-01 / MEDIA-02: encoder outputs (EncodedVideoChunk / EncodedAudioChunk)
// are charged to the page's memory budget; exceeding it closes the encoder
// with QuotaExceededError.
func TestRes01WebCodecsEncoderOutputCharged(t *testing.T) {
	w, _ := newSecureWebCodecsWindow(t, 4<<20)
	nb := w.netBudget()

	_, err := w.Eval(`(() => {
		window._encChunks = [];
		window._encErr = '';
		window._enc = new VideoEncoder({
			output(ch) { window._encChunks.push(ch); },
			error(e) { window._encErr = e.name; }
		});
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	encObj, _ := w.Eval(`window._enc`)
	c := encObj.Object().Host().(*wcCodec)
	c.state = wcConfigured
	// Emit 1 MiB chunks directly via outputVideoChunk until the 4 MiB budget triggers QuotaExceededError.
	big := make([]byte, 1<<20)
	for i := 0; i < 6; i++ {
		if c.state != wcConfigured {
			break
		}
		c.outputVideoChunk(&webcodecs.EncodedChunk{Key: true, Timestamp: int64(i), Data: big}, nil, 0, false)
	}
	v, _ := w.Eval(`window._encErr`)
	nb.mu.Lock()
	held := nb.held
	nb.mu.Unlock()
	if errName := w.toStr(v); errName != "QuotaExceededError" {
		t.Fatalf("encoder error = %q, want QuotaExceededError (held=%d)", errName, held)
	}
	if held < 3<<20 {
		t.Fatalf("expected encoder output chunks to be charged, held=%d", held)
	}
}
