import Foundation
import UIKit
import UserNotifications
import Capacitor

enum AgentTeamsBadge {
    static func set(_ count: Int, completion: (() -> Void)? = nil) {
        let clamped = max(0, count)
        if #available(iOS 16.0, *) {
            UNUserNotificationCenter.current().setBadgeCount(clamped) { _ in
                completion?()
            }
        } else {
            DispatchQueue.main.async {
                UIApplication.shared.applicationIconBadgeNumber = clamped
                completion?()
            }
        }
    }
}

@objc(AgentTeamsPushPlugin)
public class AgentTeamsPushPlugin: CAPPlugin, CAPBridgedPlugin {
    public let identifier = "AgentTeamsPushPlugin"
    public let jsName = "AgentTeamsPush"
    public let pluginMethods: [CAPPluginMethod] = [
        CAPPluginMethod(name: "setBadge", returnType: CAPPluginReturnPromise),
        CAPPluginMethod(name: "getEnvironment", returnType: CAPPluginReturnPromise)
    ]

    @objc func setBadge(_ call: CAPPluginCall) {
        let count = max(0, call.getInt("count") ?? 0)
        AgentTeamsBadge.set(count) {
            call.resolve()
        }
    }

    @objc func getEnvironment(_ call: CAPPluginCall) {
        call.resolve(["apnsEnv": Self.detectAPNsEnvironment()])
    }

    static func detectAPNsEnvironment() -> String {
        #if DEBUG
        return "sandbox"
        #else
        guard let path = Bundle.main.path(forResource: "embedded", ofType: "mobileprovision"),
              let raw = try? String(contentsOfFile: path, encoding: .isoLatin1) else {
            return "production"
        }
        if let start = raw.range(of: "<plist"),
           let end = raw.range(of: "</plist>"),
           start.lowerBound < end.upperBound,
           let plistData = String(raw[start.lowerBound..<end.upperBound]).data(using: .utf8),
           let plist = try? PropertyListSerialization.propertyList(from: plistData, options: [], format: nil) as? [String: Any],
           let entitlements = plist["Entitlements"] as? [String: Any],
           let apsEnv = entitlements["aps-environment"] as? String {
            return apsEnv == "production" ? "production" : "sandbox"
        }
        return raw.contains("<string>production</string>") ? "production" : "sandbox"
        #endif
    }
}

@objc(BridgeViewController)
class BridgeViewController: CAPBridgeViewController {
    override func capacitorDidLoad() {
        super.capacitorDidLoad()
        bridge?.registerPluginInstance(AgentTeamsPushPlugin())
    }
}
