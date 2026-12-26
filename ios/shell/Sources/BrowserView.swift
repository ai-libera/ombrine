import UIKit

/// Position within EditableMirror's local UTF-16 buffer.
final class BrowserTextPosition: UITextPosition {
    let offset: Int
    init(_ offset: Int) { self.offset = offset }
}

/// Range within EditableMirror's local UTF-16 buffer.
final class BrowserTextRange: UITextRange {
    let startOffset: Int
    let endOffset: Int

    init(start: Int, end: Int) {
        self.startOffset = min(start, end)
        self.endOffset = max(start, end)
    }

    override var start: UITextPosition { BrowserTextPosition(startOffset) }
    override var end: UITextPosition { BrowserTextPosition(endOffset) }
    override var isEmpty: Bool { startOffset == endOffset }
}

/// Main rendering surface for the Go browser. Displays frames via CALayer,
/// forwards multi-touch events, left-edge swipe back, hardware keyboard presses,
/// and implements UITextInput/UIKeyInput/UITextInputTraits for soft keyboard,
/// autocorrect, IME composition, and emoji.
final class BrowserView: UIView, UITextInput, UITextInputTraits {
    private let shell: Shell
    private let mirror = EditableMirror()
    private var shortcutFocus: (kind: Int, action: Int, deadline: DispatchTime)?
    private var activeTouches: [ObjectIdentifier: Int32] = [:]
    private var edgeBackGesture: UIScreenEdgePanGestureRecognizer?

    // UITextInput properties
    weak var inputDelegate: UITextInputDelegate?
    var markedTextStyle: [NSAttributedString.Key: Any]?
    lazy var tokenizer: UITextInputTokenizer = UITextInputStringTokenizer(textInput: self)

    init(shell: Shell) {
        self.shell = shell
        super.init(frame: .zero)
        accessibilityElementsHidden = true
        isMultipleTouchEnabled = true
        isOpaque = false
        backgroundColor = .clear
        layer.contentsGravity = .resize

        let edge = UIScreenEdgePanGestureRecognizer(target: self, action: #selector(handleEdgeBack(_:)))
        edge.edges = .left
        edge.delaysTouchesBegan = false
        edge.cancelsTouchesInView = true
        addGestureRecognizer(edge)
        edgeBackGesture = edge
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) not used")
    }

    override var canBecomeFirstResponder: Bool { true }

    private var pixelScale: CGFloat {
        window?.screen.scale ?? UIScreen.main.scale
    }

    // MARK: - Edge Swipe Back

    @objc private func handleEdgeBack(_ gr: UIScreenEdgePanGestureRecognizer) {
        if gr.state == .ended {
            let tx = gr.translation(in: self).x
            let vx = gr.velocity(in: self).x
            if tx > 48 || vx > 350 {
                shell.sendBack()
            }
        }
    }

    // MARK: - Multi-Touch -> S_TOUCH

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
        commitMarkedFromView()
        let sorted = Array(touches)
        for touch in sorted {
            let key = ObjectIdentifier(touch)
            let isFirst = activeTouches.isEmpty
            let pid = allocatePointerID()
            activeTouches[key] = pid
            sendTouch(
                action: isFirst ? Wire.actionDown : Wire.actionPointerDown,
                changedTouch: touch,
                allTouches: event?.allTouches ?? touches,
                timestamp: touch.timestamp
            )
        }
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
        guard let any = touches.first else { return }
        sendTouch(
            action: Wire.actionMove,
            changedTouch: any,
            allTouches: event?.allTouches ?? touches,
            timestamp: any.timestamp
        )
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
        let sorted = Array(touches)
        for touch in sorted {
            let key = ObjectIdentifier(touch)
            guard activeTouches[key] != nil else { continue }
            let isLast = (activeTouches.count <= 1)
            sendTouch(
                action: isLast ? Wire.actionUp : Wire.actionPointerUp,
                changedTouch: touch,
                allTouches: event?.allTouches ?? touches,
                timestamp: touch.timestamp
            )
            activeTouches.removeValue(forKey: key)
        }
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
        if let any = touches.first, !activeTouches.isEmpty {
            sendTouch(
                action: Wire.actionCancel,
                changedTouch: any,
                allTouches: event?.allTouches ?? touches,
                timestamp: any.timestamp
            )
        }
        for touch in touches {
            activeTouches.removeValue(forKey: ObjectIdentifier(touch))
        }
    }

    private func allocatePointerID() -> Int32 {
        let used = Set(activeTouches.values)
        for id in Int32(0)..<Int32(255) {
            if !used.contains(id) { return id }
        }
        return 0
    }

    private func sendTouch(action: UInt32, changedTouch: UITouch, allTouches: Set<UITouch>, timestamp: TimeInterval) {
        // Collect all currently tracked touches (plus changedTouch for up/pointerUp).
        var ordered: [(id: Int32, touch: UITouch)] = []
        ordered.reserveCapacity(min(activeTouches.count, 10))
        let changedKey = ObjectIdentifier(changedTouch)
        for t in allTouches {
            let k = ObjectIdentifier(t)
            if let pid = activeTouches[k] {
                ordered.append((pid, t))
            }
        }
        if !ordered.contains(where: { ObjectIdentifier($0.touch) == changedKey }),
           let pid = activeTouches[changedKey] {
            ordered.append((pid, changedTouch))
        }
        ordered.sort { $0.id < $1.id }
        if ordered.count > 10 {
            ordered = Array(ordered.prefix(10))
        }
        guard !ordered.isEmpty else { return }

        let actionIndex = ordered.firstIndex(where: { ObjectIdentifier($0.touch) == changedKey }) ?? 0
        let scale = Float(pixelScale)
        let timeMs = UInt32(truncatingIfNeeded: Int64(timestamp * 1000.0))
        let seq = shell.nextSeq()

        let enc = WireEnc(capacity: 24 + ordered.count * 24)
        enc.u32(action)
            .u32(UInt32(actionIndex))
            .u32(timeMs)
            .u32(seq)
            .u32(0) // meta
            .u32(UInt32(ordered.count))

        for entry in ordered {
            let loc = entry.touch.location(in: self)
            let pressure: Float
            if entry.touch.maximumPossibleForce > 0 {
                pressure = Float(entry.touch.force / entry.touch.maximumPossibleForce)
            } else {
                pressure = (action == Wire.actionUp || action == Wire.actionPointerUp) ? 0 : 1
            }
            let major = Float(entry.touch.majorRadius * 2) * scale
            let tool: UInt32
            switch entry.touch.type {
            case .pencil: tool = Wire.toolStylus
            case .indirectPointer: tool = Wire.toolMouse
            default: tool = Wire.toolFinger
            }
            enc.i32(Int(entry.id))
                .f32(Float(loc.x) * scale)
                .f32(Float(loc.y) * scale)
                .f32(pressure)
                .f32(major)
                .u32(tool)
        }
        shell.send(type: Wire.sTouch, payload: enc.done())
    }

    // MARK: - Hardware Keyboard -> S_KEY

    override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        var handled = false
        for press in presses {
            if let key = press.key, sendHardwareKey(key, down: true) {
                handled = true
            }
        }
        if !handled {
            super.pressesBegan(presses, with: event)
        }
    }

    override func pressesEnded(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
        var handled = false
        for press in presses {
            if let key = press.key, sendHardwareKey(key, down: false) {
                handled = true
            }
        }
        if !handled {
            super.pressesEnded(presses, with: event)
        }
    }

    private func sendHardwareKey(_ key: UIKey, down: Bool) -> Bool {
        // Leave registered commands to the view controller, even in a field.
        if key.modifierFlags.intersection([.command, .control, .alternate, .shift]) == .command,
           KeyMap.browserCommands.contains(key.charactersIgnoringModifiers.lowercased()) {
            return false
        }
        let kc = KeyMap.androidKeyCode(fromHID: key.keyCode.rawValue)
        let meta = KeyMap.androidMeta(from: key.modifierFlags)
        let uni = KeyMap.unicodeScalar(for: key)

        // When a text field has focus and no Ctrl/Cmd/Alt modifier is pressed,
        // let UIKit's UITextInput handle IME composition (including Backspace,
        // Return, and navigation keys) and normal character typing.
        let hasShortcutMod = key.modifierFlags.contains(.command)
            || key.modifierFlags.contains(.control)
            || key.modifierFlags.contains(.alternate)
        if isFirstResponder && !hasShortcutMod {
            if mirror.hasMarkedText {
                return false
            }
            if mirror.state != nil && uni >= 0x20 && kc != KeyMap.keycodeBackspace && kc != KeyMap.keycodeEnter {
                return false
            }
        }
        guard kc != 0 || uni != 0 else { return false }

        let seq = shell.nextSeq()
        let enc = WireEnc(capacity: 28)
        enc.u32(down ? 1 : 0)
            .u32(kc)
            .u32(UInt32(key.keyCode.rawValue))
            .u32(uni)
            .u32(meta)
            .u32(0) // repeat
            .u32(seq)
        shell.send(type: Wire.sKey, payload: enc.done())
        return true
    }

    func browserCommand(_ input: String) {
        guard KeyMap.browserCommands.contains(input), let letter = input.unicodeScalars.first else { return }
        commitMarkedFromView()
        shortcutFocus = nil
        if input == "l" || input == "t" || input == "f" {
            let action = input == "f" ? TextState.actionSearch : TextState.actionGo
            shortcutFocus = (TextState.kindSearch, action, .now() + .seconds(1))
        }
        // The shared Go UI uses Control for accelerators on GOOS=ios.
        sendKeyPress(keycode: 29 + letter.value - 97, unicode: letter.value, meta: KeyMap.metaCtrl)
    }

    private func sendKeyPress(keycode: UInt32, unicode: UInt32 = 0, meta: UInt32 = 0) {
        for down in [true, false] {
            let enc = WireEnc(capacity: 28)
            enc.u32(down ? 1 : 0).u32(keycode).u32(0).u32(unicode).u32(meta).u32(0).u32(shell.nextSeq())
            shell.send(type: Wire.sKey, payload: enc.done())
        }
    }

    // MARK: - Browser TEXT_INPUT Synchronization

    func applyTextState(_ s: TextState) {
        let old = mirror.state
        let echo = mirror.isCompositionEcho(s)
        if !echo {
            inputDelegate?.selectionWillChange(self)
            inputDelegate?.textWillChange(self)
        }
        mirror.applyBrowserState(s)
        applyTraits(s)
        if !echo {
            inputDelegate?.textDidChange(self)
            inputDelegate?.selectionDidChange(self)
        }

        if s.kind == TextState.kindNone {
            if isFirstResponder { resignFirstResponder() }
            return
        }
        let requested = shortcutFocus.map {
            $0.kind == s.kind && $0.action == s.action && DispatchTime.now() < $0.deadline
        } ?? false
        if requested { shortcutFocus = nil }
        if !isFirstResponder && (s.shouldShow || requested) {
            becomeFirstResponder()
        } else if isFirstResponder && !s.sameTraits(as: old) {
            reloadInputViews()
        }
    }

    // MARK: - UITextInputTraits

    // UIKit queries these through the optional read/write Objective-C
    // protocol. Getter-only Swift properties do not satisfy it.
    var keyboardType: UIKeyboardType = .default
    var returnKeyType: UIReturnKeyType = .default
    var isSecureTextEntry = false
    var autocorrectionType: UITextAutocorrectionType = .no
    var spellCheckingType: UITextSpellCheckingType = .no
    var autocapitalizationType: UITextAutocapitalizationType = .none
    var smartInsertDeleteType: UITextSmartInsertDeleteType = .no
    var smartQuotesType: UITextSmartQuotesType = .no
    var smartDashesType: UITextSmartDashesType = .no
    /// Keeps the Passwords button of iOS AutoFill off password fields. iOS adds
    /// it to any secure field, whatever its page, frame or origin, and lists
    /// the user's logins for "Ombrine": no public API ties that list to a
    /// site. Without a type, or with an unrelated one, the button stays; with
    /// the type for one-time codes it was gone on the versions tried (iOS
    /// 26.4.1, 27.0, 27.3). Apple does not document that, so check it again on
    /// new versions. iOS may offer codes here instead: from text messages not
    /// bound to a domain, and verification codes saved on the device. Neither
    /// is tied to the site. Codes bound to a domain go only to apps associated
    /// with that domain, which Ombrine never is.
    var textContentType: UITextContentType!

    private func applyTraits(_ st: TextState) {
        isSecureTextEntry = st.kind == TextState.kindPassword
        textContentType = st.offersNoLogins ? .oneTimeCode : nil
        autocorrectionType = st.allowsCorrection ? .yes : .no
        spellCheckingType = st.allowsCorrection ? .yes : .no
        smartInsertDeleteType = st.allowsCorrection ? .default : .no
        smartQuotesType = st.allowsCorrection ? .default : .no
        smartDashesType = st.allowsCorrection ? .default : .no
        autocapitalizationType = st.kind == TextState.kindText && st.isMultiline ? .sentences : .none

        switch st.kind {
        case TextState.kindURL: keyboardType = .URL
        case TextState.kindEmail: keyboardType = .emailAddress
        case TextState.kindNumber: keyboardType = .numberPad
        case TextState.kindDecimal: keyboardType = st.isSigned ? .numbersAndPunctuation : .decimalPad
        case TextState.kindTel: keyboardType = .phonePad
        case TextState.kindSearch: keyboardType = .webSearch
        default: keyboardType = .default
        }
        switch st.action {
        case TextState.actionGo: returnKeyType = .go
        case TextState.actionSearch: returnKeyType = .search
        case TextState.actionSend: returnKeyType = .send
        case TextState.actionNext: returnKeyType = .next
        case TextState.actionDone: returnKeyType = .done
        default:
            if st.isMultiline || st.kind == TextState.kindNone { returnKeyType = .default }
            else if st.kind == TextState.kindURL { returnKeyType = .go }
            else if st.kind == TextState.kindSearch { returnKeyType = .search }
            else { returnKeyType = .done }
        }
    }

    // MARK: - UIKeyInput

    var hasText: Bool {
        return mirror.utf16Length > 0 || (mirror.state?.hasText == false)
    }

    // Bound optimistic edits while the browser is catching up. COMMIT is
    // limited to 64 KiB on the wire and the engine caps preedit at 4 KiB.
    private func accepts(_ text: String, limit: Int = 64 << 10) -> Bool {
        text.utf8.count <= limit && mirror.utf16Length + text.utf16.count <= 128 << 10
    }

    func insertText(_ text: String) {
        guard accepts(text) else { return }
        if let st = mirror.state, !st.isMultiline && (text == "\n" || text == "\r") {
            unmarkText()
            let act = st.wireEditorAction
            let enc = WireEnc(capacity: 4)
            enc.u32(act)
            shell.send(type: Wire.sAction, payload: enc.done())
            if st.shouldDismissOnAction {
                resignFirstResponder()
            }
            return
        }
        mirror.insertCommitted(text)
        let enc = WireEnc(capacity: 8 + text.utf8.count)
        enc.i32(1).str(text)
        shell.send(type: Wire.sCommit, payload: enc.done())
    }

    func deleteBackward() {
        switch mirror.applyDeleteBackward() {
        case .composeUpdate(let updated):
            sendPreedit(updated)
        case .deleteSelection, .fallbackBackspace:
            sendKeyPress(keycode: KeyMap.keycodeBackspace)
        case .deleteBefore(let count):
            let enc = WireEnc(capacity: 8)
            enc.i32(count).i32(0)
            shell.send(type: Wire.sDelete, payload: enc.done())
        }
    }

    // MARK: - UITextInput

    var beginningOfDocument: UITextPosition { BrowserTextPosition(0) }
    var endOfDocument: UITextPosition { BrowserTextPosition(mirror.utf16Length) }

    var selectedTextRange: UITextRange? {
        get {
            BrowserTextRange(start: mirror.selStart, end: mirror.selEnd)
        }
        set {
            guard let r = newValue as? BrowserTextRange else { return }
            if mirror.hasMarkedText {
                // SELECT implicitly commits on the wire. Clause selections
                // inside marked text belong only to the input method.
                if r.startOffset >= mirror.markedStart && r.endOffset <= mirror.markedEnd {
                    mirror.setSelection(start: r.startOffset, end: r.endOffset)
                    return
                }
                finishPreedit()
            }
            mirror.setSelection(start: r.startOffset, end: r.endOffset)
            sendSelection()
        }
    }

    var markedTextRange: UITextRange? {
        guard mirror.hasMarkedText else { return nil }
        return BrowserTextRange(start: mirror.markedStart, end: mirror.markedEnd)
    }

    func text(in range: UITextRange) -> String? {
        guard let r = range as? BrowserTextRange else { return nil }
        return mirror.substring(start: r.startOffset, end: r.endOffset)
    }

    func replace(_ range: UITextRange, withText text: String) {
        guard let r = range as? BrowserTextRange else { return }
        guard accepts(text) else { return }
        if mirror.hasMarkedText { finishPreedit() }
        let (gStart, gEnd) = mirror.replaceLocal(start: r.startOffset, end: r.endOffset, with: text)
        if text.isEmpty {
            // Collapse caret to end of range and delete backwards so exact range is removed.
            let sel = WireEnc(capacity: 8)
            sel.i32(gEnd).i32(gEnd)
            shell.send(type: Wire.sSelect, payload: sel.done())
            let len = max(0, gEnd - gStart)
            if len > 0 {
                let del = WireEnc(capacity: 8)
                del.i32(len).i32(0)
                shell.send(type: Wire.sDelete, payload: del.done())
            }
        } else {
            let sel = WireEnc(capacity: 8)
            sel.i32(gStart).i32(gEnd)
            shell.send(type: Wire.sSelect, payload: sel.done())
            let com = WireEnc(capacity: 8 + text.utf8.count)
            com.i32(1).str(text)
            shell.send(type: Wire.sCommit, payload: com.done())
        }
    }

    func setMarkedText(_ markedText: String?, selectedRange: NSRange) {
        let text = markedText ?? ""
        guard (!text.isEmpty || mirror.hasMarkedText), accepts(text, limit: 4096) else { return }
        mirror.setMarked(text, selectedRange: selectedRange)
        sendPreedit(text)
    }

    private func sendPreedit(_ text: String) {
        let enc = WireEnc(capacity: 8 + text.utf8.count)
        enc.i32(1).str(text)
        shell.send(type: text.isEmpty ? Wire.sCommit : Wire.sCompose, payload: enc.done())
    }

    private func commitMarkedFromView() {
        guard mirror.hasMarkedText else { return }
        inputDelegate?.textWillChange(self)
        unmarkText()
        inputDelegate?.textDidChange(self)
    }

    func unmarkText() {
        guard mirror.hasMarkedText else { return }
        let restore = mirror.selStart != mirror.markedEnd || mirror.selEnd != mirror.markedEnd
        finishPreedit()
        if restore { sendSelection() }
    }

    private func finishPreedit() {
        mirror.unmark()
        shell.send(type: Wire.sFinish)
    }

    private func sendSelection() {
        let enc = WireEnc(capacity: 8)
        enc.i32(mirror.globalSelStart).i32(mirror.globalSelEnd)
        shell.send(type: Wire.sSelect, payload: enc.done())
    }

    func textRange(from fromPosition: UITextPosition, to toPosition: UITextPosition) -> UITextRange? {
        guard let a = fromPosition as? BrowserTextPosition,
              let b = toPosition as? BrowserTextPosition else { return nil }
        return BrowserTextRange(start: a.offset, end: b.offset)
    }

    func position(from position: UITextPosition, offset: Int) -> UITextPosition? {
        guard let p = position as? BrowserTextPosition else { return nil }
        let (next, overflow) = p.offset.addingReportingOverflow(offset)
        guard !overflow else { return nil }
        guard next >= 0, next <= mirror.utf16Length else { return nil }
        return BrowserTextPosition(next)
    }

    func position(from position: UITextPosition, in direction: UITextLayoutDirection, offset: Int) -> UITextPosition? {
        switch direction {
        case .left, .up:
            guard offset != Int.min else { return nil }
            return self.position(from: position, offset: -offset)
        case .right, .down:
            return self.position(from: position, offset: offset)
        @unknown default:
            return nil
        }
    }

    func compare(_ position: UITextPosition, to other: UITextPosition) -> ComparisonResult {
        guard let a = position as? BrowserTextPosition,
              let b = other as? BrowserTextPosition else { return .orderedSame }
        if a.offset < b.offset { return .orderedAscending }
        if a.offset > b.offset { return .orderedDescending }
        return .orderedSame
    }

    func offset(from: UITextPosition, to toPosition: UITextPosition) -> Int {
        guard let a = from as? BrowserTextPosition,
              let b = toPosition as? BrowserTextPosition else { return 0 }
        return b.offset - a.offset
    }

    func position(within range: UITextRange, farthestIn direction: UITextLayoutDirection) -> UITextPosition? {
        guard let r = range as? BrowserTextRange else { return nil }
        switch direction {
        case .left, .up: return BrowserTextPosition(r.startOffset)
        case .right, .down: return BrowserTextPosition(r.endOffset)
        @unknown default: return BrowserTextPosition(r.startOffset)
        }
    }

    func characterRange(byExtending position: UITextPosition, in direction: UITextLayoutDirection) -> UITextRange? {
        guard let p = position as? BrowserTextPosition else { return nil }
        switch direction {
        case .left, .up: return BrowserTextRange(start: 0, end: p.offset)
        case .right, .down: return BrowserTextRange(start: p.offset, end: mirror.utf16Length)
        @unknown default: return BrowserTextRange(start: p.offset, end: p.offset)
        }
    }

    func baseWritingDirection(for position: UITextPosition, in direction: UITextStorageDirection) -> NSWritingDirection {
        return .natural
    }

    func setBaseWritingDirection(_ writingDirection: NSWritingDirection, for range: UITextRange) {}

    func firstRect(for range: UITextRange) -> CGRect {
        return caretRect(for: range.start)
    }

    func caretRect(for position: UITextPosition) -> CGRect {
        guard let st = mirror.state else { return .zero }
        let s = max(1, pixelScale)
        let x = CGFloat(st.x0) / s
        let y = CGFloat(st.y0) / s
        let w = max(2, CGFloat(st.x1 - st.x0) / s)
        let h = max(16, CGFloat(st.y1 - st.y0) / s)
        return CGRect(x: x, y: y, width: w, height: h)
    }

    func selectionRects(for range: UITextRange) -> [UITextSelectionRect] {
        return []
    }

    func closestPosition(to point: CGPoint) -> UITextPosition? {
        return BrowserTextPosition(mirror.selEnd)
    }

    func closestPosition(to point: CGPoint, within range: UITextRange) -> UITextPosition? {
        return range.end
    }

    func characterRange(at point: CGPoint) -> UITextRange? {
        return BrowserTextRange(start: mirror.selStart, end: mirror.selEnd)
    }
}
