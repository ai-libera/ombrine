import UIKit
import UserNotifications

/// Web notification IDs are scoped to this browser process. An old tap
/// must never focus an unrelated tab after a restart.
final class LocalNotifications: NSObject, UNUserNotificationCenterDelegate {
    static let shared = LocalNotifications()
    private let prefix = UUID().uuidString + "."
    private let center = UNUserNotificationCenter.current()
    private var live = Set<UInt32>()

    func install() {
        center.delegate = self
        center.setNotificationCategories([UNNotificationCategory(
            identifier: "web", actions: [], intentIdentifiers: [], options: .customDismissAction)])
    }

    private func event(_ id: UInt32, _ code: UInt32) {
        let enc = WireEnc(capacity: 8)
        enc.u32(id).u32(code)
        Shell.shared.send(type: Wire.sNotifyEvent, payload: enc.done())
    }

    func show(_ id: UInt32, flags: UInt32, title: String, body: String, source: String) {
        let download = flags & 2 != 0
        guard live.count < 256 else { event(id, 3); return }
        live.insert(id)
        let content = UNMutableNotificationContent()
        content.title = title
        content.subtitle = source
        content.body = body
        content.categoryIdentifier = download ? "download" : "web"
        if flags & 1 == 0 { content.sound = .default }
        let key = prefix + String(id)
        center.requestAuthorization(options: [.alert, .sound]) { granted, _ in
            DispatchQueue.main.async {
                guard self.live.contains(id) else { return }
                guard granted else {
                    self.live.remove(id)
                    self.event(id, 3)
                    return
                }
                self.center.add(UNNotificationRequest(identifier: key, content: content, trigger: nil)) { error in
                    DispatchQueue.main.async {
                        if !self.live.contains(id) {
                            self.close(id)
                        } else if error != nil {
                            self.live.remove(id)
                            self.event(id, 3)
                        } else if download {
                            self.live.remove(id)
                        }
                    }
                }
            }
        }
    }

    func close(_ id: UInt32) {
        live.remove(id)
        let keys = [prefix + String(id)]
        center.removePendingNotificationRequests(withIdentifiers: keys)
        center.removeDeliveredNotifications(withIdentifiers: keys)
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler done: @escaping (UNNotificationPresentationOptions) -> Void) {
        done([.banner, .list, .sound])
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler done: @escaping () -> Void) {
        DispatchQueue.main.async {
            defer { done() }
            let request = response.notification.request
            if request.content.categoryIdentifier == "download" {
                Shell.shared.openDownloads()
                return
            }
            guard request.identifier.hasPrefix(self.prefix),
                  let id = UInt32(request.identifier.dropFirst(self.prefix.count)),
                  self.live.remove(id) != nil else { return }
            if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
                self.event(id, 1)
            }
            self.event(id, 2)
        }
    }
}

extension Shell {
    func downloadAction(_ code: UInt32, scope: UInt32, token: String = "") {
        let enc = WireEnc(capacity: 12)
        enc.u32(scope).u32(code).str(token)
        send(type: Wire.sDownloadAction, payload: enc.done())
    }
}

/// Keep networking in Go. Leave time for the checkpoint before suspension.
final class DownloadBackground {
    struct Status: Decodable {
        let Private: Bool
        let Count: Int
        let Checkpoint: String?
    }
    let replies = DownloadCheckpoint()
    private let actions = DispatchQueue(label: "org.ombrine.browser.downloads")
    private var saving: DispatchGroup?
    static let shared = DownloadBackground()
    private var active = Set<Bool>()
    private var task: UIBackgroundTaskIdentifier = .invalid
    private var backgrounded = false

    func update(_ status: Status) {
        if status.Count > 0 { active.insert(status.Private) }
        else { active.remove(status.Private) }
        if saving != nil { return }
        if active.isEmpty { end() }
        else if backgrounded { begin() }
    }

    func begin() {
        backgrounded = true
        guard !active.isEmpty, task == .invalid, saving == nil else { return }
        task = UIApplication.shared.beginBackgroundTask(withName: "downloads") {
            // UIKit may freeze us as soon as the assertion ends. Bound
            // the wait in case storage or the browser is unavailable.
            self.checkpoint()
            _ = self.saving?.wait(timeout: .now() + .milliseconds(750))
            self.end()
        }
        if task == .invalid { checkpoint(); return }
        let current = task
        DispatchQueue.main.asyncAfter(deadline: .now() + 15) {
            guard self.task == current else { return }
            self.checkpoint()
        }
    }

    private func checkpoint() {
        guard saving == nil else { return }
        let scopes = active
        let token = String(Shell.shared.nextSeq())
        let group = replies.start(token, scopes: scopes)
        saving = group
        actions.async {
            for scope in scopes {
                Shell.shared.downloadAction(5, scope: scope ? 1 : 0, token: token)
            }
        }
        group.notify(queue: .main) {
            if self.saving === group { self.end() }
        }
    }

    private func end() {
        if task != .invalid {
            UIApplication.shared.endBackgroundTask(task)
            task = .invalid
        }
    }

    func resume() {
        backgrounded = false
        end()
        if saving != nil {
            saving = nil
            replies.reset()
            actions.async {
                for scope: UInt32 in [0, 1] { Shell.shared.downloadAction(6, scope: scope) }
            }
        }
    }
}
