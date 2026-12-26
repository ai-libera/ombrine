import UIKit

@MainActor private final class InputObserver: NSObject, UITextInputDelegate {
    var events: [String] = []
    #if compiler(>=6.1)
    @available(iOS 18.4, *)
    func conversationContext(_ context: UIConversationContext?, didChange textInput: UITextInput?) {}
    #endif
    func selectionWillChange(_ textInput: UITextInput?) {}
    func selectionDidChange(_ textInput: UITextInput?) {}
    func textWillChange(_ textInput: UITextInput?) {
        events.append(textInput?.markedTextRange == nil ? "empty" : "marked")
    }
    func textDidChange(_ textInput: UITextInput?) {
        events.append(textInput?.markedTextRange == nil ? "committed" : "pending")
    }
}

// Run in a simulator process without starting the browser. The view still
// has to answer UIKit synchronously before any Go round trip.
@main
struct InputSimulator {
    @MainActor static func main() {
        let window = UIWindow(frame: CGRect(x: 0, y: 0, width: 393, height: 852))
        let controller = BrowserViewController(shell: .shared)
        window.rootViewController = controller
        window.makeKeyAndVisible()
        let commands = controller.keyCommands ?? []
        precondition(commands.count == 5)
        for key in ["l", "t", "w", "r", "f"] {
            precondition(commands.contains { $0.input == key && $0.modifierFlags == .command })
        }
        let view = controller.browserView
        let traits: UITextInputTraits = view
        var state = TextState()
        state.flags = TextState.flagHasText
        for kind in [TextState.kindURL, TextState.kindEmail, TextState.kindPassword] {
            state.kind = kind
            view.applyTextState(state)
            precondition(traits.isSecureTextEntry == (kind == TextState.kindPassword))
            // The type for one-time codes keeps the Passwords button away.
            precondition((traits.textContentType ?? nil) == (kind == TextState.kindPassword ? .oneTimeCode : nil))
            precondition(traits.autocorrectionType == .no && traits.spellCheckingType == .no)
            precondition(traits.smartQuotesType == .no && traits.smartDashesType == .no)
        }
        // Address bar (search layout + Go): space key, Go return key, no correction.
        state.kind = TextState.kindSearch
        state.action = TextState.actionGo
        view.applyTextState(state)
        precondition(traits.keyboardType == .webSearch && traits.returnKeyType == .go)
        precondition(traits.autocorrectionType == .no && traits.spellCheckingType == .no)
        // Signed number field vs unsigned decimal pad.
        state.kind = TextState.kindDecimal
        state.action = TextState.actionDefault
        state.flags = TextState.flagHasText | TextState.flagSigned
        view.applyTextState(state)
        precondition(traits.keyboardType == .numbersAndPunctuation)
        state.flags = TextState.flagHasText
        view.applyTextState(state)
        precondition(traits.keyboardType == .decimalPad)
        // Command-L, T and F must activate first responder without a touch tap.
        for (cmd, action) in [("l", TextState.actionGo), ("t", TextState.actionGo), ("f", TextState.actionSearch)] {
            view.applyTextState(TextState())
            precondition(!view.isFirstResponder)
            view.browserCommand(cmd)
            var focus = TextState()
            focus.kind = TextState.kindSearch
            focus.action = action
            focus.flags = TextState.flagHasText
            view.applyTextState(focus)
            precondition(view.isFirstResponder)
        }
        state.kind = TextState.kindText
        state.action = TextState.actionDefault
        state.flags = TextState.flagHasText
        view.applyTextState(state)
        precondition(traits.autocorrectionType == .yes && traits.isSecureTextEntry == false)
        precondition((traits.textContentType ?? nil) == nil)
        view.setMarkedText("にほん", selectedRange: NSRange(location: 0, length: 2))
        precondition(view.selectedTextRange.flatMap { view.text(in: $0) } == "にほ")
        view.selectedTextRange = BrowserTextRange(start: 1, end: 2)
        view.deleteBackward()
        precondition(view.markedTextRange.flatMap { view.text(in: $0) } == "にん")
        view.insertText("人")
        view.setMarkedText("ni", selectedRange: NSRange(location: 2, length: 0))
        view.setMarkedText(nil, selectedRange: NSRange(location: 0, length: 0))
        view.setMarkedText("한", selectedRange: NSRange(location: 1, length: 0))
        view.unmarkText()
        let range = view.textRange(from: view.beginningOfDocument, to: view.endOfDocument)
        precondition(view.markedTextRange == nil && range.flatMap { view.text(in: $0) } == "人한")
        let observer = InputObserver()
        view.inputDelegate = observer
        view.setMarkedText("字", selectedRange: NSRange(location: 1, length: 0))
        view.browserCommand("w")
        precondition(observer.events == ["marked", "committed"])
        observer.events = []
        view.setMarkedText("字", selectedRange: NSRange(location: 1, length: 0))
        view.unmarkText()
        precondition(observer.events.isEmpty)
        print("InputSimulator passed")
    }
}
