package app

import (
	"context"
	"fmt"
	"sync"
)

// MemoryUserStore is a thread-safe in-memory UserStore for the auth example.
// Replace it with a database-backed implementation in production.
type MemoryUserStore struct {
	mu      sync.Mutex
	nextID  int
	byID    map[string]User
	byEmail map[string]string
}

// NewMemoryUserStore returns an empty in-memory UserStore.
func NewMemoryUserStore() *MemoryUserStore {
	return &MemoryUserStore{
		byID:    make(map[string]User),
		byEmail: make(map[string]string),
	}
}

func (s *MemoryUserStore) FindByID(_ context.Context, id string) (User, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	return u, ok, nil
}

func (s *MemoryUserStore) FindByEmail(_ context.Context, email string) (User, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byEmail[email]
	if !ok {
		return User{}, false, nil
	}
	u, ok := s.byID[id]
	return u, ok, nil
}

func (s *MemoryUserStore) Create(_ context.Context, email, passwordHash string) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.byEmail[email]; exists {
		return User{}, ErrEmailTaken
	}
	s.nextID++
	u := User{
		ID:             fmt.Sprintf("user-%d", s.nextID),
		Email:          email,
		PasswordHash:   passwordHash,
		SessionVersion: 1,
	}
	s.byID[u.ID] = u
	s.byEmail[email] = u.ID
	return u, nil
}

func (s *MemoryUserStore) SetPassword(_ context.Context, user User, passwordHash string, sessionVersion int) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[user.ID]
	if !ok || u.PasswordHash != user.PasswordHash || u.SessionVersion != user.SessionVersion {
		return false, nil
	}
	u.PasswordHash, u.SessionVersion = passwordHash, sessionVersion
	s.byID[user.ID] = u
	return true, nil
}

// RevokeSessions increments a user's SessionVersion so every previously issued
// session cookie for that user is rejected on the next request.
func (s *MemoryUserStore) RevokeSessions(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byID[id]
	if !ok {
		return nil
	}
	u.SessionVersion++
	s.byID[id] = u
	return nil
}
