package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lavieAll/elasticvue/cli/internal/config"
	"github.com/lavieAll/elasticvue/cli/internal/es"
)

type Store struct {
	Dir     string
	Profile string
}

func New(dir, profile string) *Store {
	if profile == "" {
		profile = "default"
	}
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '_'
		}
	}, profile)
	return &Store{Dir: dir, Profile: safe}
}

type HistoryEntry struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Body   string `json:"body,omitempty"`
	At     string `json:"at"`
}

type SavedQuery struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Body        string `json:"body,omitempty"`
	At          string `json:"at"`
}

type SavedSearch struct {
	Name  string         `json:"name"`
	Index string         `json:"index"`
	Body  map[string]any `json:"body"`
	At    string         `json:"at"`
}

func (s *Store) path(name string) string {
	return filepath.Join(s.Dir, name+"-"+s.Profile+".json")
}

func (s *Store) load(name string, target any) error {
	data, err := os.ReadFile(s.path(name))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return es.Configf("cannot read state file: %v", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, target); err != nil {
		backup := s.path(name) + ".corrupt"
		_ = os.Rename(s.path(name), backup)
		return es.Configf("state file %q was corrupt, moved to %q", s.path(name), backup)
	}
	return nil
}

func (s *Store) save(name string, value any) error {
	if err := config.EnsureDir(s.Dir); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return es.Internalf(err, "cannot encode state")
	}
	return config.WriteFileAtomic(s.path(name), append(data, '\n'), 0o600)
}

func (s *Store) LoadHistory() ([]HistoryEntry, error) {
	entries := []HistoryEntry{}
	if err := s.load("history", &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *Store) AppendHistory(entry HistoryEntry, limit int) error {
	entries, err := s.LoadHistory()
	if err != nil {
		return err
	}
	entry.At = time.Now().Format(time.RFC3339)
	entries = append(entries, entry)
	if limit <= 0 {
		limit = 1000
	}
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	return s.save("history", entries)
}

func (s *Store) ClearHistory() error {
	return s.save("history", []HistoryEntry{})
}

func (s *Store) LoadSaved() ([]SavedQuery, error) {
	saved := []SavedQuery{}
	if err := s.load("saved", &saved); err != nil {
		return nil, err
	}
	return saved, nil
}

func (s *Store) SaveQuery(query SavedQuery) error {
	saved, err := s.LoadSaved()
	if err != nil {
		return err
	}
	query.At = time.Now().Format(time.RFC3339)
	found := false
	for index := range saved {
		if saved[index].Name == query.Name {
			saved[index] = query
			found = true
			break
		}
	}
	if !found {
		saved = append(saved, query)
	}
	sort.Slice(saved, func(a, b int) bool { return saved[a].Name < saved[b].Name })
	return s.save("saved", saved)
}

func (s *Store) RemoveQuery(name string) error {
	saved, err := s.LoadSaved()
	if err != nil {
		return err
	}
	filtered := make([]SavedQuery, 0, len(saved))
	found := false
	for _, query := range saved {
		if query.Name == name {
			found = true
			continue
		}
		filtered = append(filtered, query)
	}
	if !found {
		return es.NotFoundf("saved query " + name + " does not exist")
	}
	return s.save("saved", filtered)
}

func (s *Store) LoadSearchHistory() ([]SavedSearch, error) {
	entries := []SavedSearch{}
	if err := s.load("search-history", &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func (s *Store) AppendSearchHistory(entry SavedSearch, limit int) error {
	entries, err := s.LoadSearchHistory()
	if err != nil {
		return err
	}
	entry.At = time.Now().Format(time.RFC3339)
	entries = append(entries, entry)
	if limit <= 0 {
		limit = 100
	}
	if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	return s.save("search-history", entries)
}

func (s *Store) ClearSearchHistory() error {
	return s.save("search-history", []SavedSearch{})
}

func (s *Store) LoadSavedSearches() ([]SavedSearch, error) {
	saved := []SavedSearch{}
	if err := s.load("search-saved", &saved); err != nil {
		return nil, err
	}
	return saved, nil
}

func (s *Store) SaveSearch(search SavedSearch) error {
	saved, err := s.LoadSavedSearches()
	if err != nil {
		return err
	}
	search.At = time.Now().Format(time.RFC3339)
	found := false
	for index := range saved {
		if saved[index].Name == search.Name {
			saved[index] = search
			found = true
			break
		}
	}
	if !found {
		saved = append(saved, search)
	}
	sort.Slice(saved, func(a, b int) bool { return saved[a].Name < saved[b].Name })
	return s.save("search-saved", saved)
}

func (s *Store) RemoveSearch(name string) error {
	saved, err := s.LoadSavedSearches()
	if err != nil {
		return err
	}
	filtered := make([]SavedSearch, 0, len(saved))
	found := false
	for _, search := range saved {
		if search.Name == name {
			found = true
			continue
		}
		filtered = append(filtered, search)
	}
	if !found {
		return es.NotFoundf("saved search " + name + " does not exist")
	}
	return s.save("search-saved", filtered)
}

func (s *Store) Audit(action string, details map[string]string, enabled bool) error {
	if !enabled {
		return nil
	}
	if err := config.EnsureDir(s.Dir); err != nil {
		return err
	}
	entry := map[string]any{
		"at":      time.Now().Format(time.RFC3339),
		"profile": s.Profile,
		"action":  action,
		"details": details,
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return es.Internalf(err, "cannot encode audit entry")
	}
	file, err := os.OpenFile(filepath.Join(s.Dir, "audit.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return es.Configf("cannot open audit log: %v", err)
	}
	defer file.Close()
	_, err = file.Write(append(data, '\n'))
	return err
}
