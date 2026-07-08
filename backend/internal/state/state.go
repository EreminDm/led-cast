// Package state — источник истины о текущей композиции (§2), поверх store (M2).
package state

import (
	"sync"

	"ledcast/internal/model"
	"ledcast/internal/store"
)

// State кэширует активную композицию и резолвит плейлисты зон через store.
type State struct {
	st *store.Store

	mu     sync.RWMutex
	compID string
	comp   model.Composition
}

// New загружает первую (активную) композицию из store.
func New(st *store.Store) (*State, error) {
	s := &State{st: st}
	id, err := st.FirstCompositionID()
	if err != nil {
		return nil, err
	}
	s.compID = id
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// Reload перечитывает текущую композицию из store.
func (s *State) Reload() error {
	s.mu.RLock()
	id := s.compID
	s.mu.RUnlock()
	c, err := s.st.GetComposition(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.comp = c
	s.mu.Unlock()
	return nil
}

// SetActiveComposition переключает активную композицию (планировщик, §8).
func (s *State) SetActiveComposition(id string) error {
	s.mu.Lock()
	s.compID = id
	s.mu.Unlock()
	return s.Reload()
}

// Composition возвращает копию текущей композиции.
func (s *State) Composition() model.Composition {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.comp
}

// CompositionID возвращает id активной композиции.
func (s *State) CompositionID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.compID
}

// ZonePlaylists возвращает резолвнутые плейлисты для зон, у которых он задан.
func (s *State) ZonePlaylists() map[string]model.Playlist {
	comp := s.Composition()
	out := make(map[string]model.Playlist)
	for _, z := range comp.Zones {
		if z.Playlist == "" {
			continue
		}
		pl, err := s.st.GetPlaylist(z.Playlist)
		if err != nil {
			continue // плейлист мог быть удалён; зона покажет пусто
		}
		out[z.ID] = pl
	}
	return out
}

// Layer возвращает слой текущей композиции по id.
func (s *State) Layer(id string) (model.Layer, bool) {
	comp := s.Composition()
	for _, l := range comp.Layers {
		if l.ID == id {
			return l, true
		}
	}
	return model.Layer{}, false
}

// ZonePlaylist возвращает плейлист конкретной зоны.
func (s *State) ZonePlaylist(zoneID string) (model.Playlist, bool) {
	comp := s.Composition()
	for _, z := range comp.Zones {
		if z.ID != zoneID {
			continue
		}
		if z.Playlist == "" {
			return model.Playlist{}, false
		}
		pl, err := s.st.GetPlaylist(z.Playlist)
		if err != nil {
			return model.Playlist{}, false
		}
		return pl, true
	}
	return model.Playlist{}, false
}
