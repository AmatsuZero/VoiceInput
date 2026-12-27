import AppKit
import WebKit

/// Load the same file URL the native HUD will use, without a dev server or WebKit preferences overrides.
@MainActor
final class OfflineHUDSmoke: NSObject, WKNavigationDelegate {
    private let webView = WKWebView(frame: NSRect(x: 0, y: 0, width: 500, height: 250))

    func run(url: URL) {
        webView.navigationDelegate = self
        webView.loadFileURL(url, allowingReadAccessTo: url.deletingLastPathComponent())
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        Task {
            for _ in 0 ..< 40 {
                let mounted = try? await webView.evaluateJavaScript("document.querySelector('#root').childElementCount > 0")
                if mounted as? Bool == true {
                    print("Offline HUD mounted in WKWebView")
                    exit(EXIT_SUCCESS)
                }
                try? await Task.sleep(for: .milliseconds(100))
            }
            fail("Offline HUD loaded but did not mount")
        }
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: any Error) {
        fail("Offline HUD could not load its file URL")
    }
}

private func fail(_ message: String) -> Never {
    FileHandle.standardError.write(Data((message + "\n").utf8))
    exit(EXIT_FAILURE)
}

guard CommandLine.arguments.count == 2 else {
    fail("Pass the HUD index.html path to this smoke test")
}

let url = URL(fileURLWithPath: CommandLine.arguments[1])
let app = NSApplication.shared
let probe = OfflineHUDSmoke()
probe.run(url: url)
Task { @MainActor in
    try await Task.sleep(for: .seconds(10))
    fail("Offline HUD load timed out")
}

withExtendedLifetime(probe) { app.run() }
