package server

import "sync"

// pageMutex is an in-process per-page mutex store.
// Keys are "user/file". Entries are cleaned up when their refcount drops to 0.
type pageMutex struct {
	mu      sync.Mutex
	entries map[string]*pageMutexEntry
}

type pageMutexEntry struct {
	mu  sync.Mutex
	ref int
}

func newPageMutex() *pageMutex {
	return &pageMutex{entries: make(map[string]*pageMutexEntry)}
}

// Lock acquires the per-page mutex for key and returns a function to release it.
func (pm *pageMutex) Lock(key string) func() {
	pm.mu.Lock()
	e, ok := pm.entries[key]
	if !ok {
		e = &pageMutexEntry{}
		pm.entries[key] = e
	}
	e.ref++
	pm.mu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		pm.mu.Lock()
		e.ref--
		if e.ref == 0 {
			delete(pm.entries, key)
		}
		pm.mu.Unlock()
	}
}
