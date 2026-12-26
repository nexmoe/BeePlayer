package mainwin

// Video underneath a paint hole cannot be sampled by refractive Glass.
func (w *MainWindow) useVideoGlass() bool {
	return w.underlayActive == nil || !w.underlayActive.Get()
}
