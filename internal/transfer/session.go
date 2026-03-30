package transfer

import (
	"sync"
	"time"

	"github.com/abdalla/GhostDrop/internal/security"
)

type SessionToken struct {
	Token      string
	ExpiresAt  time.Time
	Revoked    bool
	CreatedAt  time.Time
	LastSeenAt time.Time
}

type SessionStore struct {
	mu     sync.Mutex
	tokens map[string]*SessionToken
}

func NewSessionStore() *SessionStore {
	return &SessionStore{tokens: map[string]*SessionToken{}}
}

func (s *SessionStore) CreateSessionToken(ttl time.Duration) (string, error) {
	token, err := security.NewToken(24)
	if err != nil {
		return "", err
	}

	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[token] = &SessionToken{
		Token:      token,
		ExpiresAt:  now.Add(ttl),
		CreatedAt:  now,
		LastSeenAt: now,
	}
	return token, nil
}

func (s *SessionStore) ValidateSessionToken(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	st, ok := s.tokens[token]
	if !ok || st.Revoked || time.Now().After(st.ExpiresAt) {
		return false
	}

	st.LastSeenAt = time.Now()
	return true
}

func (s *SessionStore) RevokeSessionToken(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	st, ok := s.tokens[token]
	if !ok {
		return false
	}

	st.Revoked = true
	st.LastSeenAt = time.Now()
	return true
}

func (s *SessionStore) CleanupExpired() {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	for token, st := range s.tokens {
		if st.Revoked || now.After(st.ExpiresAt) {
			delete(s.tokens, token)
		}
	}
}
