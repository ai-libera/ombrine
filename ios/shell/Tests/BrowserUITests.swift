import XCTest

final class BrowserUITests: XCTestCase {
    func testAccessibility() {
        let app = XCUIApplication(bundleIdentifier: "org.ombrine.browser")
        app.activate()
        let elements = app.descendants(matching: .any)
        let save = elements.matching(NSPredicate(format: "label == %@", "AX Save")).firstMatch
        XCTAssertTrue(save.waitForExistence(timeout: 30))
        print(app.debugDescription)
        for label in ["AX Name", "AX Help", "Tabs", "Address and search bar", "AX Pass"] {
            XCTAssertTrue(elements.matching(NSPredicate(format: "label BEGINSWITH %@", label)).firstMatch.exists, label)
        }
        XCTAssertFalse(app.debugDescription.contains("Secret999"))
        XCTAssertFalse(app.buttons["RootWebArea"].exists)
        XCTAssertFalse(app.buttons["New Tab"].exists)
        app.buttons["Tabs"].tap()
        XCTAssertTrue(app.buttons["Done"].waitForExistence(timeout: 5))
        XCTAssertFalse(save.exists)
        app.buttons["Done"].tap()
        XCTAssertTrue(save.waitForExistence(timeout: 5))
    }
}
