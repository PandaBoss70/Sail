import Foundation
import UserNotifications

// Shows the engine's notify messages as system notifications. Any failure (permission refused, no app bundle in a
// development run) is ignored: a notification is never essential.
final class Notifier: NSObject, UNUserNotificationCenterDelegate {
    private var center: UNUserNotificationCenter? {
        // UNUserNotificationCenter needs a bundle identifier; a bare development binary has none.
        Bundle.main.bundleIdentifier == nil ? nil : UNUserNotificationCenter.current()
    }

    func post(title: String, body: String) {
        guard let center else { return }
        center.delegate = self
        let content = UNMutableNotificationContent()
        content.title = title
        content.body = body
        let request = UNNotificationRequest(identifier: UUID().uuidString, content: content, trigger: nil)
        // The first call asks the user; later calls return the stored answer at once.
        center.requestAuthorization(options: [.alert, .sound]) { granted, _ in
            if granted { center.add(request) { _ in } }
        }
    }

    // Show the banner even while Sail is the active app.
    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .sound])
    }
}
