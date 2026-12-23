// LanTube iOS wrapper (xtool project). Gives the web app real-app privileges:
// audio keeps playing when the app goes to the background or the screen locks
// (UIBackgroundModes in Info.plist), inline video playback, and the system PiP
// control on the video.
//
// Edit SITE_URL to your server address.

import SwiftUI
import WebKit

let SITE_URL = "https://YOUR-LAN-ADDRESS:8443"

final class Web: NSObject, UIViewRepresentable {
    let web = WKWebView(frame: .zero, configuration: {
        let c = WKWebViewConfiguration()
        c.allowsInlineMediaPlayback = true
        c.mediaTypesRequiringUserActionForPlayback = []
        c.allowsPictureInPictureMediaPlayback = true
        return c
    }())

    func makeUIView(context: Context) -> WKWebView {
        web.allowsBackForwardNavigationGestures = true
        web.load(URLRequest(url: URL(string: SITE_URL)!))
        return web
    }

    func updateUIView(_ uiView: WKWebView, context: Context) {}
}

@main
struct LanTubeApp: App {
    var body: some Scene {
        WindowGroup {
            Web().ignoresSafeArea()
        }
    }
}
