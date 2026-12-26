package webapi_test

import (
	"testing"

	"browser/webapi"
	"browser/webapi/webapitest"
)

// TestRTCErrorDOMExceptionInheritanceAndClone verifies that RTCError inherits
// name/message/code from DOMException.prototype instead of shadowing them on
// RTCError.prototype, and that structuredClone works on RTCError.
func TestRTCErrorDOMExceptionInheritanceAndClone(t *testing.T) {
	env, _, msg := rtcVnetEnv()
	if msg != "" {
		t.Fatal(msg)
	}
	e := webapitest.New(t, "<body></body>", webapitest.Options{
		URL:      "https://example.test/",
		WrapHost: func(h *webapitest.Host) webapi.Host { return rtcHost{Host: h, env: env} },
	})
	e.W.InstallRTCForTest()

	e.Expect(`Object.getOwnPropertyDescriptor(RTCError.prototype, 'name') === undefined`, "true")
	e.Expect(`Object.getOwnPropertyDescriptor(RTCError.prototype, 'message') === undefined`, "true")
	e.Expect(`Object.getOwnPropertyDescriptor(RTCError.prototype, 'code') === undefined`, "true")
	e.Run(`var err = new RTCError({errorDetail: 'sctp-failure', sctpCauseCode: 7}, 'boom');`)
	e.Expect(`Object.getOwnPropertyDescriptor(DOMException.prototype, 'name').get.call(err)`, "OperationError")
	e.Expect(`Object.getOwnPropertyDescriptor(DOMException.prototype, 'message').get.call(err)`, "boom")
	e.Expect(`Object.getOwnPropertyDescriptor(DOMException.prototype, 'code').get.call(err)`, "0")
	e.Expect(`var cl = structuredClone(err); [cl instanceof DOMException, cl.name, cl.message].join(',')`, "true,OperationError,boom")
}
