import Foundation
import CoreGraphics

struct AXRecord {
    struct ID: Hashable {
        let tree: UInt32
        let node: UInt64
    }

    struct Flags: OptionSet {
        let rawValue: UInt32
        static let control = Flags(rawValue: 1)
        static let selected = Flags(rawValue: 2)
        static let disabled = Flags(rawValue: 4)
        static let secure = Flags(rawValue: 8)
        static let live = Flags(rawValue: 16)
        static let adjustable = Flags(rawValue: 32)
        static let editable = Flags(rawValue: 64)
        static let activate = Flags(rawValue: 128)
    }

    let id: ID
    let flags: Flags
    let pixels: CGRect
    let role, label, value, hint: String

    init(_ d: inout WireDec) throws {
        id = try ID(tree: d.u32(), node: d.u64())
        flags = Flags(rawValue: try d.u32())
        let x = try d.i32(), y = try d.i32(), right = try d.i32(), bottom = try d.i32()
        guard x >= 0, y >= 0, right > x, bottom > y,
              right <= Wire.maxDim, bottom <= Wire.maxDim else { throw WireError.badHeader }
        pixels = CGRect(x: x, y: y, width: right - x, height: bottom - y)
        role = try d.str(max: 64)
        label = try d.str(max: 1024)
        let text = try d.str(max: 1024), description = try d.str(max: 512)
        value = flags.contains(.secure) ? "" : text
        hint = flags.contains(.secure) ? "" : description
    }

    func action(_ op: UInt32) -> Data {
        WireEnc().u32(1).u32(id.tree).u64(id.node).u32(op).done()
    }
}

struct AXWindow {
    var screen: Bool
    var announcement: String
    let records: [AXRecord]

    init(_ payload: Data) throws {
        var d = WireDec(payload)
        guard try d.u32() == 1 else { throw WireError.badHeader }
        screen = try d.u32() != 0
        announcement = try d.str(max: 1024)
        let count = Int(try d.u32())
        guard count <= 512 else { throw WireError.invalidLength(count) }
        var seen = Set<AXRecord.ID>()
        var items = [AXRecord]()
        for _ in 0..<count {
            let item = try AXRecord(&d)
            guard seen.insert(item.id).inserted else { throw WireError.badHeader }
            items.append(item)
        }
        guard d.remaining == 0 else { throw WireError.badHeader }
        records = items
    }
}

#if canImport(UIKit)
import UIKit

// Only one pending window even when the main thread is busy.
final class AXInbox {
    private let lock = NSLock()
    private var pending: AXWindow?

    func enqueue(_ update: AXWindow, shell: Shell) {
        lock.lock()
        defer { lock.unlock() }
        var next = update
        if let old = pending {
            next.screen = next.screen || old.screen
            if !update.screen && next.announcement.isEmpty { next.announcement = old.announcement }
            pending = next
            return
        }
        pending = next
        DispatchQueue.main.async { [weak shell] in
            self.lock.lock()
            let window = self.pending
            self.pending = nil
            self.lock.unlock()
            if let window = window { shell?.viewController?.accessibilitySurface.pageAX?.apply(window) }
        }
    }
}

// UIKit treats a UITextInput view as a leaf. Give its virtual siblings
// a plain container with the same bounds, outside that responder subtree.
final class AccessibilitySurface: UIView {
    var pageAX: PageAccessibility?

    override var accessibilityElements: [Any]? {
        get { pageAX?.children() }
        set { super.accessibilityElements = newValue }
    }

    override func accessibilityScroll(_ direction: UIAccessibilityScrollDirection) -> Bool {
        pageAX?.scroll(direction) == true
    }
}

private final class PageElement: UIAccessibilityElement {
    weak var owner: PageAccessibility?
    var record: AXRecord

    init(_ record: AXRecord, view: AccessibilitySurface, owner: PageAccessibility) {
        self.owner = owner
        self.record = record
        super.init(accessibilityContainer: view)
    }

    func update(_ item: AXRecord, view: AccessibilitySurface) {
        record = item
        accessibilityIdentifier = "web.\(item.id.tree).\(item.id.node)"
        accessibilityLabel = item.label.isEmpty ? item.role : item.label
        if item.flags.contains(.secure) {
            accessibilityLabel = (accessibilityLabel ?? "") + ", " + NSLocalizedString("secure text field", comment: "Password field label suffix")
        }
        accessibilityValue = item.value.isEmpty ? nil : item.value
        accessibilityHint = item.hint.isEmpty ? nil : item.hint
        let scale = view.window?.screen.scale ?? UIScreen.main.scale
        let rect = item.pixels.applying(CGAffineTransform(scaleX: 1 / scale, y: 1 / scale))
        accessibilityFrame = UIAccessibility.convertToScreenCoordinates(rect, in: view)
        var traits: UIAccessibilityTraits = []
        switch item.role {
        case "heading": traits.insert(.header)
        case "link": traits.insert(.link)
        case "image": traits.insert(.image)
        case "searchbox": traits.insert(.searchField)
        case "textbox": break
        default:
            if item.flags.contains(.control) || item.flags.contains(.activate) {
                if !item.flags.contains(.adjustable) { traits.insert(.button) }
            } else {
                traits.insert(.staticText)
            }
        }
        if item.flags.contains(.adjustable) { traits.insert(.adjustable) }
        if item.flags.contains(.selected) { traits.insert(.selected) }
        if item.flags.contains(.disabled) { traits.insert(.notEnabled) }
        if item.flags.contains(.live) { traits.insert(.updatesFrequently) }
        accessibilityTraits = traits
    }

    override func accessibilityActivate() -> Bool {
        record.flags.contains(.activate) && owner?.send(self, 1) == true
    }

    override func accessibilityIncrement() {
        if record.flags.contains(.adjustable) { _ = owner?.send(self, 2) }
    }

    override func accessibilityDecrement() {
        if record.flags.contains(.adjustable) { _ = owner?.send(self, 3) }
    }

    override func accessibilityScroll(_ direction: UIAccessibilityScrollDirection) -> Bool {
        owner?.scroll(direction) == true
    }
}

final class PageAccessibility: NSObject {
    private weak var view: AccessibilitySurface?
    private let shell: Shell
    private var enabled = false
    private var lease: Timer?
    private var elements = [PageElement]()

    init(view: AccessibilitySurface, shell: Shell) {
        self.view = view
        self.shell = shell
        super.init()
        for name in [UIAccessibility.voiceOverStatusDidChangeNotification,
                     UIAccessibility.switchControlStatusDidChangeNotification,
                     UIAccessibility.assistiveTouchStatusDidChangeNotification,
                     UIApplication.didBecomeActiveNotification,
                     UIApplication.didEnterBackgroundNotification] {
            NotificationCenter.default.addObserver(self, selector: #selector(statusChanged(_:)), name: name, object: nil)
        }
    }

    #if targetEnvironment(simulator) && DEBUG
    func testFixture() {
        guard let port = UInt16(ProcessInfo.processInfo.environment["OMBRINE_AX_PORT"] ?? ""),
              port > 1024 else { return }
        shell.sendIntent(kind: 1, text: "http://127.0.0.1:\(port)/")
    }
    #endif

    @objc private func statusChanged(_ notification: Notification) {
        refresh()
    }

    private var listening: Bool {
        UIAccessibility.isVoiceOverRunning || UIAccessibility.isSwitchControlRunning ||
            UIAccessibility.isAssistiveTouchRunning
    }

    func refresh() {
        if listening {
            lease?.invalidate()
            lease = nil
        }
        let on = UIApplication.shared.applicationState != .background && (listening || lease != nil)
        guard enabled != on,
              shell.send(type: Wire.sAccessibility, payload: WireEnc().u32(1).u32(on ? 1 : 0).done()) else { return }
        enabled = on
        if !on {
            elements = []
            view?.accessibilityCustomRotors = nil
        }
    }

    // Automation can query the container without a VoiceOver status change.
    func children() -> [Any] {
        if !listening {
            if let timer = lease {
                timer.fireDate = Date(timeIntervalSinceNow: 15)
            } else {
                lease = Timer.scheduledTimer(withTimeInterval: 15, repeats: false) { [weak self] _ in
                    self?.lease = nil
                    self?.refresh()
                }
                refresh()
            }
        }
        return elements
    }

    func apply(_ window: AXWindow) {
        guard enabled, let view = view else { return }
        let old = Dictionary(uniqueKeysWithValues: elements.map { ($0.record.id, $0) })
        elements = window.records.map { item in
            let element = old[item.id] ?? PageElement(item, view: view, owner: self)
            element.update(item, view: view)
            return element
        }
        if view.accessibilityCustomRotors == nil {
            view.accessibilityCustomRotors = [
                rotor("Headings") { $0.role == "heading" },
                rotor("Links") { $0.role == "link" },
                rotor("Form controls") { $0.flags.contains(.control) && $0.role != "link" }
            ]
        }
        UIAccessibility.post(notification: window.screen ? .screenChanged : .layoutChanged, argument: nil)
        if !window.announcement.isEmpty {
            UIAccessibility.post(notification: .announcement, argument: window.announcement)
        }
    }

    private func rotor(_ name: String, matching: @escaping (AXRecord) -> Bool) -> UIAccessibilityCustomRotor {
        UIAccessibilityCustomRotor(name: NSLocalizedString(name, comment: "Accessibility rotor")) { [weak self] predicate in
            guard let items = self?.elements else { return nil }
            let step = predicate.searchDirection == .next ? 1 : -1
            let current = predicate.currentItem.targetElement as? PageElement
            var i = items.firstIndex { $0 === current } ?? (step > 0 ? -1 : items.count)
            for _ in items.indices {
                i += step
                guard items.indices.contains(i) else { break }
                if matching(items[i].record) {
                    return UIAccessibilityCustomRotorItemResult(targetElement: items[i], targetRange: nil)
                }
            }
            return nil
        }
    }

    fileprivate func send(_ item: PageElement, _ op: UInt32) -> Bool {
        enabled && !item.record.flags.contains(.disabled) && elements.contains { $0 === item } &&
            shell.send(type: Wire.sAXAction, payload: item.record.action(op))
    }

    func scroll(_ direction: UIAccessibilityScrollDirection) -> Bool {
        guard enabled else { return false }
        let op: UInt32
        switch direction {
        case .up, .previous: op = 4
        case .down, .next: op = 5
        case .left: op = 6
        case .right: op = 7
        default: return false
        }
        let payload = WireEnc().u32(1).u32(0).u64(0).u32(op).done()
        guard shell.send(type: Wire.sAXAction, payload: payload) else { return false }
        UIAccessibility.post(notification: .pageScrolled, argument: nil)
        return true
    }
}
#endif
