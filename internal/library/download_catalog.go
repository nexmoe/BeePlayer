package library

import (
	"encoding/json"
	"io/fs"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

// Keep only the selected public episode and the same card fields as a
// progress write. A download alone must not create a play or favorite.
func DownloadCatalogJSON(play CatalogPlayback) (string, error) {
	if play.Record.Card.Live || !vfs.ValidCatalogID(play.Record.Card.ID) || !vfs.ValidCatalogPath(play.Episode.Path) {
		return "", fs.ErrInvalid
	}
	play.Record.Card = syncCatalogCard(play.Record.Card)
	play.Episode.ArtworkURL = ""
	play.Episode.Sources = nil
	data, err := json.Marshal(play)
	return string(data), err
}

func (d Download) CatalogPlayback() (CatalogPlayback, bool) {
	var play CatalogPlayback
	if d.CatalogJSON == "" || json.Unmarshal([]byte(d.CatalogJSON), &play) != nil || d.RemotePath != play.Episode.Path || d.SourceID != play.Record.SourceID {
		return CatalogPlayback{}, false
	}
	return play, true
}
