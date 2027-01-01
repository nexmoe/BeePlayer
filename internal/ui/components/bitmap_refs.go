package components

import (
	"weak"

	"github.com/egoist/mygo/ui"
)

// BitmapRefs lets a view being rebuilt reuse pixels still owned by the UI or
// renderer. It does not extend the lifetime of any bitmap. Synchronize access
// with the surrounding view or cache.
type BitmapRefs map[string]weak.Pointer[ui.Bitmap]

func (r BitmapRefs) Get(key string) *ui.Bitmap {
	ref := r[key]
	bmp := ref.Value()
	if bmp == nil {
		delete(r, key)
	}
	return bmp
}

func (r *BitmapRefs) Remember(key string, bmp *ui.Bitmap) {
	if bmp == nil {
		return
	}
	if *r == nil {
		*r = make(BitmapRefs)
	}
	refs := *r
	const limit = 1024
	if _, known := refs[key]; !known && len(refs) >= limit {
		for k, ref := range refs {
			if ref.Value() == nil {
				delete(refs, k)
			}
		}
		if len(refs) >= limit {
			for k := range refs {
				delete(refs, k)
				break
			}
		}
	}
	refs[key] = weak.Make(bmp)
}
