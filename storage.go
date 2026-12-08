package main

import (
	"slices"
	"sync"
)

type albumStore interface {
	// An empty artist disables filtering; otherwise the match is exact.
	count(artist string) int
	// listPage returns detached albums and the matching total from one snapshot.
	listPage(page albumPage) ([]album, int)
	get(id string) (album, bool)
	create(album) bool
	// update replaces the stored album with the same ID and reports whether it existed.
	update(album) bool
	patch(id string, changes albumPatch) (album, bool)
	delete(id string) bool
}

// albumPage selects matching albums in collection order. An empty artist
// disables filtering. A zero limit is unbounded, and offset must be non-negative.
type albumPage struct {
	artist string
	limit  int
	offset int
}

type inMemoryAlbumStore struct {
	mu     sync.RWMutex
	albums []album
}

var _ albumStore = (*inMemoryAlbumStore)(nil)

func newAlbumStore(albums []album) *inMemoryAlbumStore {
	return &inMemoryAlbumStore{albums: append([]album(nil), albums...)}
}

func (s *inMemoryAlbumStore) count(artist string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total := 0
	for _, candidate := range s.albums {
		if matchesArtist(candidate, artist) {
			total++
		}
	}
	return total
}

func (s *inMemoryAlbumStore) listPage(page albumPage) ([]album, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var albums []album
	total := 0
	for _, candidate := range s.albums {
		if !matchesArtist(candidate, page.artist) {
			continue
		}
		if total >= page.offset && (page.limit == 0 || len(albums) < page.limit) {
			albums = append(albums, candidate)
		}
		total++
	}
	return albums, total
}

// matchesArtist is the single filter rule for count and listPage: an empty
// artist matches every album, otherwise the match is exact and case-sensitive.
func matchesArtist(candidate album, artist string) bool {
	return artist == "" || candidate.Artist == artist
}

func (s *inMemoryAlbumStore) get(id string) (album, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if index := s.indexOfID(id); index >= 0 {
		return s.albums[index], true
	}
	return album{}, false
}

func (s *inMemoryAlbumStore) create(newAlbum album) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.indexOfID(newAlbum.ID) >= 0 {
		return false
	}
	s.albums = append(s.albums, newAlbum)
	return true
}

func (s *inMemoryAlbumStore) update(updatedAlbum album) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index := s.indexOfID(updatedAlbum.ID); index >= 0 {
		s.albums[index] = updatedAlbum
		return true
	}
	return false
}

func (s *inMemoryAlbumStore) patch(id string, changes albumPatch) (album, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index := s.indexOfID(id); index >= 0 {
		updatedAlbum := changes.apply(s.albums[index])
		s.albums[index] = updatedAlbum
		return updatedAlbum, true
	}
	return album{}, false
}

func (s *inMemoryAlbumStore) delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if index := s.indexOfID(id); index >= 0 {
		s.albums = slices.Delete(s.albums, index, index+1)
		return true
	}
	return false
}

// indexOfID requires the caller to hold a read or write lock on s.mu.
func (s *inMemoryAlbumStore) indexOfID(id string) int {
	return slices.IndexFunc(s.albums, func(candidate album) bool {
		return candidate.ID == id
	})
}

func seedAlbums() []album {
	return []album{
		{ID: "1", Title: "Blue Train", Artist: "John Coltrane", Price: 56.99},
		{ID: "2", Title: "Jeru", Artist: "Gerry Mulligan", Price: 17.99},
		{ID: "3", Title: "Sarah Vaughan and Clifford Brown", Artist: "Sarah Vaughan", Price: 39.99},
	}
}
