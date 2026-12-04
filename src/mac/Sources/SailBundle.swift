import Foundation

// Whether an app bundle is Sail. Launch Services keeps default handlers by bundle identifier, so any copy of Sail (the
// one in Applications, one on the mounted DMG, a development build) counts; the path is compared only when either
// side has no identifier (a bare development binary, an unreadable bundle).
enum SailBundle {
    static func isSail(_ url: URL, ownID: String? = Bundle.main.bundleIdentifier,
                       ownURL: URL = Bundle.main.bundleURL) -> Bool {
        if let ownID, let id = Bundle(url: url)?.bundleIdentifier {
            return id == ownID
        }
        return url.resolvingSymlinksInPath().standardizedFileURL.path
            == ownURL.resolvingSymlinksInPath().standardizedFileURL.path
    }
}
