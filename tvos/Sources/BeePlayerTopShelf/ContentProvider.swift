import BeePlayerCore
import Foundation
import TVServices

/// Apple TV Home Screen Top Shelf Provider surfacing BeePlayer's "Continue Watching"
/// and "Spotlight" shelves with direct deep links (`beeplayer://play/...`).
public final class ContentProvider: TVTopShelfContentProvider {
    public override func loadTopShelfContent() async -> (any TVTopShelfContent)? {
        let continueItems = TopShelfSharedStore.loadContinueWatching()
        let featuredItems = TopShelfSharedStore.loadFeatured()

        var sections: [TVTopShelfItemCollection<TVTopShelfSectionedItem>] = []

        if !continueItems.isEmpty {
            let mapped = continueItems.map { snapshot -> TVTopShelfSectionedItem in
                let item = TVTopShelfSectionedItem(identifier: snapshot.id)
                item.title = snapshot.subtitle.isEmpty ? snapshot.title : "\(snapshot.title) — \(snapshot.subtitle)"
                item.imageShape = .hdtv
                item.playbackProgress = min(1.0, max(0.0, snapshot.progressRatio))
                if let imageURL = snapshot.imageURL {
                    item.setImageURL(imageURL, for: .screenScale1x)
                    item.setImageURL(imageURL, for: .screenScale2x)
                }
                item.playAction = TVTopShelfAction(url: snapshot.playDeepLink)
                item.displayAction = TVTopShelfAction(url: snapshot.displayDeepLink)
                return item
            }
            let section = TVTopShelfItemCollection(items: mapped)
            section.title = "Continue Watching"
            sections.append(section)
        }

        if !featuredItems.isEmpty {
            let mapped = featuredItems.map { snapshot -> TVTopShelfSectionedItem in
                let item = TVTopShelfSectionedItem(identifier: "featured-\(snapshot.id)")
                item.title = snapshot.title
                item.imageShape = .hdtv
                if let imageURL = snapshot.imageURL {
                    item.setImageURL(imageURL, for: .screenScale1x)
                    item.setImageURL(imageURL, for: .screenScale2x)
                }
                item.playAction = TVTopShelfAction(url: snapshot.playDeepLink)
                item.displayAction = TVTopShelfAction(url: snapshot.displayDeepLink)
                return item
            }
            let section = TVTopShelfItemCollection(items: mapped)
            section.title = "Cinema Spotlight"
            sections.append(section)
        }

        guard !sections.isEmpty else {
            return nil
        }
        return TVTopShelfSectionedContent(sections: sections)
    }
}
