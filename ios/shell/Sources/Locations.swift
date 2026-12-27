import CoreLocation
import Foundation

// Main queue only. Keep the delegate alive while the system prompt is up.
final class Locations {
    private var streams = [UInt32: LocationStream]()
    private var active = false

    func foreground(_ visible: Bool) {
        active = visible
        for stream in Array(streams.values) { stream.foreground(visible) }
    }

    func clear() {
        for stream in streams.values { stream.foreground(false) }
        streams.removeAll()
    }

    func update(_ id: UInt32, start: Bool, precise: Bool, high: Bool) {
        streams.removeValue(forKey: id)?.foreground(false)
        guard start else { return }
        guard streams.count < 8 else {
            LocationStream.sendError(id, 2)
            return
        }
        let stream = LocationStream(id, precise: precise, high: high)
        stream.finished = { [weak self] in self?.streams.removeValue(forKey: id) }
        streams[id] = stream
        stream.foreground(active)
    }
}

private final class LocationStream: NSObject, CLLocationManagerDelegate {
    private let manager = CLLocationManager()
    private let id: UInt32
    private let precise: Bool
    private let high: Bool
    private var visible = false
    private var asked = false
    var finished: (() -> Void)?

    init(_ id: UInt32, precise: Bool, high: Bool) {
        self.id = id
        self.precise = precise
        self.high = high
        super.init()
        manager.delegate = self
    }

    func foreground(_ on: Bool) {
        visible = on
        if on { locationManagerDidChangeAuthorization(manager) }
        else { manager.stopUpdatingLocation() }
    }

    func locationManagerDidChangeAuthorization(_ manager: CLLocationManager) {
        guard visible else { return }
        switch manager.authorizationStatus {
        case .notDetermined:
            if !asked {
                asked = true
                manager.requestWhenInUseAuthorization()
            }
        case .authorizedAlways, .authorizedWhenInUse:
            if !precise || manager.accuracyAuthorization == .reducedAccuracy {
                manager.desiredAccuracy = kCLLocationAccuracyReduced
            } else {
                manager.desiredAccuracy = high ? kCLLocationAccuracyBest : kCLLocationAccuracyHundredMeters
            }
            manager.startUpdatingLocation()
        default:
            fail(1)
        }
    }

    static func sendError(_ id: UInt32, _ code: UInt32) {
        let enc = WireEnc(capacity: 12)
        enc.u32(1).u32(id).u32(code)
        Shell.shared.send(type: 27, payload: enc.done())
    }

    private func fail(_ code: UInt32) {
        guard visible else { return }
        foreground(false)
        Self.sendError(id, code)
        finished?()
    }

    func locationManager(_ manager: CLLocationManager, didFailWithError error: Error) {
        let code = (error as? CLError)?.code
        if code != .locationUnknown { fail(code == .denied ? 1 : 2) }
    }

    func locationManager(_ manager: CLLocationManager, didUpdateLocations fixes: [CLLocation]) {
        guard visible, let f = fixes.last, f.horizontalAccuracy >= 0 else { return }
        let millis = f.timestamp.timeIntervalSince1970 * 1000
        guard millis > 0, millis < 1e15 else { return }
        let enc = WireEnc(capacity: 72)
        enc.u32(1).u32(id).u64(UInt64(millis))
        for value in [f.coordinate.latitude, f.coordinate.longitude, f.horizontalAccuracy,
                      f.verticalAccuracy >= 0 ? f.altitude : Double.nan,
                      f.verticalAccuracy >= 0 ? f.verticalAccuracy : Double.nan,
                      f.course >= 0 ? f.course : Double.nan, f.speed >= 0 ? f.speed : Double.nan] {
            enc.u64(value.bitPattern)
        }
        Shell.shared.send(type: 26, payload: enc.done())
    }
}
