import UIKit
import UserNotifications
import Capacitor

@UIApplicationMain
class AppDelegate: UIResponder, UIApplicationDelegate {

    var window: UIWindow?

    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?) -> Bool {
        return true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        NotificationCenter.default.post(name: .capacitorDidRegisterForRemoteNotifications, object: deviceToken)
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        NotificationCenter.default.post(name: .capacitorDidFailToRegisterForRemoteNotifications, object: error)
    }

    func application(_ application: UIApplication,
                     didReceiveRemoteNotification userInfo: [AnyHashable: Any],
                     fetchCompletionHandler completionHandler: @escaping (UIBackgroundFetchResult) -> Void) {
        let aps = userInfo["aps"] as? [AnyHashable: Any]
        let badge = Self.intValue(aps?["badge"]) ?? Self.intValue(userInfo["unread_total"])
        let center = UNUserNotificationCenter.current()
        let group = DispatchGroup()

        if userInfo["op"] as? String == "dismiss" {
            if badge == 0 {
                center.removeAllDeliveredNotifications()
            } else if let tag = userInfo["tag"] as? String, !tag.isEmpty {
                group.enter()
                center.getDeliveredNotifications { notifications in
                    let ids = notifications.compactMap { notification -> String? in
                        let content = notification.request.content
                        let matched = content.threadIdentifier == tag || (content.userInfo["tag"] as? String) == tag
                        return matched ? notification.request.identifier : nil
                    }
                    if !ids.isEmpty {
                        center.removeDeliveredNotifications(withIdentifiers: ids)
                    }
                    group.leave()
                }
            }
        }

        if let count = badge {
            group.enter()
            AgentTeamsBadge.set(count) {
                group.leave()
            }
        }

        group.notify(queue: .main) {
            completionHandler(.newData)
        }
    }

    private static func intValue(_ value: Any?) -> Int? {
        if value is Bool { return nil }
        if let int = value as? Int { return int }
        if let num = value as? NSNumber { return num.intValue }
        if let str = value as? String, let int = Int(str) { return int }
        return nil
    }

    func application(_ application: UIApplication,
                     configurationForConnecting connectingSceneSession: UISceneSession,
                     options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let config = UISceneConfiguration(name: "Default Configuration",
                                          sessionRole: connectingSceneSession.role)
        config.delegateClass = SceneDelegate.self
        return config
    }
}
