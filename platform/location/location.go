// Package location connects browser permission decisions to OS providers.
package location

import "math"

// Fix uses WGS84 degrees, metres, metres per second and Unix milliseconds.
// Unknown optional measurements are nil.
type Fix struct {
	Latitude, Longitude, Accuracy              float64
	Altitude, AltitudeAccuracy, Heading, Speed *float64
	Timestamp                                  int64
}

func (f Fix) Valid() bool {
	if !(math.Abs(f.Latitude) <= 90 && math.Abs(f.Longitude) <= 180 && f.Accuracy >= 0 && f.Accuracy <= 1e8 && f.Timestamp > 0) {
		return false
	}
	for _, v := range []*float64{f.Altitude, f.AltitudeAccuracy, f.Heading, f.Speed} {
		if v != nil && !(math.Abs(*v) <= 1e8) {
			return false
		}
	}
	return (f.AltitudeAccuracy == nil || *f.AltitudeAccuracy >= 0) && (f.Speed == nil || *f.Speed >= 0) && (f.Heading == nil || *f.Heading >= 0 && *f.Heading < 360)
}

// Provider starts asynchronously. A nonzero error (1 denied, 2 unavailable)
// ends the subscription. Stop must tolerate late callbacks.
type Provider interface {
	StartLocation(precise, high bool, report func(Fix, int)) (stop func())
}

// System is nil when the desktop has no supported service.
func System() Provider { return desktop }

var desktop Provider
