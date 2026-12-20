import AppKit
import SafariServices

// Set this class as NSExtensionPrincipalClass in the Safari Web Extension target.
final class SafariExtensionHandler: NSObject, NSExtensionRequestHandling {
    func beginRequest(with context: NSExtensionContext) {
        guard
            let item = context.inputItems.first as? NSExtensionItem,
            let message = item.userInfo?[SFExtensionMessageKey] as? [String: Any],
            let source = message["url"] as? String,
            let destination = beePlayerURL(source)
        else {
            reply(false, to: context)
            return
        }

        DispatchQueue.main.async {
            self.reply(NSWorkspace.shared.open(destination), to: context)
        }
    }

    private func reply(_ ok: Bool, to context: NSExtensionContext) {
        let response = NSExtensionItem()
        response.userInfo = [SFExtensionMessageKey: ["ok": ok]]
        context.completeRequest(returningItems: [response])
    }
}

func beePlayerURL(_ source: String) -> URL? {
    guard let scheme = URLComponents(string: source)?.scheme?.lowercased(),
          ["http", "https", "file", "ftp", "rtsp", "rtmp"].contains(scheme) else { return nil }
    var components = URLComponents()
    components.scheme = "beeplayer"
    components.host = "weblink"
    components.queryItems = [URLQueryItem(name: "url", value: source)]
    // URLComponents leaves '+' unescaped, while the app decodes it as a space in query values.
    components.percentEncodedQuery = components.percentEncodedQuery?
        .replacingOccurrences(of: "+", with: "%2B")
    return components.url
}
