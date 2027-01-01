package library

import (
	"io/fs"
	"slices"

	"github.com/egoist/mygo/plugins/sqlite"
)

// The public sync entry points materialize pending rows and apply portableWork
// before serializing or importing the records.
func exportWorksTx(tx *sqlite.Tx) ([]Work, error) {
	return listWorksTx(tx, syncWorkFilter)
}

func importWorksTx(tx *sqlite.Tx, works []Work) error {
	for _, w := range works {
		local, err := putWorkTx(tx, w, false)
		if err != nil {
			return err
		}
		if w.ID < local.ID {
			if err := adoptWorkIDTx(tx, local, w); err != nil {
				return err
			}
		}
		if DecodeMediaMetadata(w.Item.MetadataJSON).ScrapeEditedAt > 0 {
			current, err := getWorkTx(tx, local.ID)
			if err != nil {
				return err
			}
			if err := projectWorkLockTx(tx, current); err != nil {
				return err
			}
		}
		for _, alias := range w.Aliases {
			if err := shareWorkAliasTx(tx, alias); err != nil {
				return err
			}
		}
	}
	return nil
}

// Devices can discover the same work under different source aliases before
// either has synced. Choosing the smaller primary ID is independent of which
// peer sends first. The previous primary remains a permanent redirect.
func adoptWorkIDTx(tx *sqlite.Tx, local, incoming Work) error {
	rows, err := tx.Query("SELECT 1 FROM works WHERE id=?", incoming.ID)
	if err != nil {
		return err
	}
	if len(rows.Values) > 0 {
		return fs.ErrInvalid
	}
	// putWorkTx has already merged the metadata. When both clocks and edit
	// priorities tie, use the same peer's title on both devices.
	ml, mi := DecodeMediaMetadata(local.Item.MetadataJSON), DecodeMediaMetadata(incoming.Item.MetadataJSON)
	preferIncoming := !preferWork(local, incoming, ml, mi)
	w, _ := mergeWork(incoming.ID, local, incoming, preferIncoming)
	w.Aliases = append(w.Aliases, local.ID)
	w.Aliases = slices.DeleteFunc(w.Aliases, func(a string) bool { return a == incoming.ID })
	slices.Sort(w.Aliases)
	w.Aliases = slices.Compact(w.Aliases)
	// Updating the alias rows in place retains their publication and source
	// revision bindings. Removing the old work then drops only its obsolete
	// metadata, lookup keys, and episode rows.
	if err := storeWorkTx(tx, w); err != nil {
		return err
	}
	_, err = tx.Execute("DELETE FROM works WHERE id=?", local.ID)
	return err
}
