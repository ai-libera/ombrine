import Foundation
import CoreGraphics

@main
struct AccessibilityTests {
    static func main() throws {
        let header = WireEnc().u32(1).u32(1).str("Updated").u32(1)
        let record = WireEnc().u32(7).u64(0xffffffffffffffff).u32(201)
            .i32(10).i32(20).i32(60).i32(80)
            .str("textbox").str("Password").str("secret").str("private").done()
        let data = header.done() + record
        let window = try AXWindow(data)
        precondition(window.screen && window.announcement == "Updated")
        precondition(window.records.count == 1)
        let item = window.records[0]
        precondition(item.label == "Password" && item.value.isEmpty && item.hint.isEmpty)
        precondition(item.flags.contains([.activate, .control, .editable, .secure]))
        precondition(item.pixels == CGRect(x: 10, y: 20, width: 50, height: 60))
        precondition(item.action(1) == WireEnc().u32(1).u32(7).u64(UInt64.max).u32(1).done())
        for end in 0..<data.count {
            precondition((try? AXWindow(data.prefix(end))) == nil)
        }
        let invalid = [
            WireEnc().u32(2).u32(0).str("").u32(0).done(),
            WireEnc().u32(1).u32(0).str("").u32(513).done(),
            WireEnc().u32(1).u32(0).str("").u32(2).done() + record + record,
            data + Data([0])
        ]
        for payload in invalid { precondition((try? AXWindow(payload)) == nil) }
        print("Accessibility codec checks passed")
    }
}
