package dcmstore

// ViewCacheBytes is what the store's cache of Query/Retrieve Views holds.
func ViewCacheBytes(s *Store) int64 {
	s.views.mu.Lock()
	defer s.views.mu.Unlock()
	return s.views.bytes
}
