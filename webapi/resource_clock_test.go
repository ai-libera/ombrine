package webapi_test

import (
	"testing"
	"time"

	"browser/webapi"
)

func TestResourceClockMatchesNow(t *testing.T) {
	e := newEnv(t, "")
	e.Advance(100 * time.Microsecond)
	e.Run("var before = performance.now()")
	e.W.AddResourceTiming(webapi.ResourceTiming{Name: "http://example.test/a", InitiatorType: "img", StartTime: e.Clock, ResponseEnd: e.Clock, CORSSameOrigin: true})
	e.Expect("performance.getEntriesByType('resource')[0].startTime === before", "true")
}
