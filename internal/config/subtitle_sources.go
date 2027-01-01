package config

// OnlineSubtitleProviderIDs preserves a saved single-provider choice until the
// user first edits the list. A saved empty list explicitly disables all sources.
func OnlineSubtitleProviderIDs(s *Store) []string {
	if s == nil {
		return nil
	}
	if !s.HasOverride(KeyOnlineSubProviders) && s.HasOverride(KeyOnlineSubProvider) {
		if id := s.String(KeyOnlineSubProvider); id != "" {
			return []string{id}
		}
	}
	return s.Strings(KeyOnlineSubProviders)
}
