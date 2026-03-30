package p2p

import (
	"context"
	"sync"

	"github.com/pion/webrtc/v4"
)

type Session struct {
	ID   string `json:"id"`
	SDP  string `json:"sdp"`
	Type string `json:"type"`
}

type Manager struct {
	mu       sync.Mutex
	api      *webrtc.API
	peers    map[string]*webrtc.PeerConnection
	sessions map[string]Session
}

func NewManager() *Manager {
	engine := webrtc.MediaEngine{}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(&engine))
	return &Manager{api: api, peers: map[string]*webrtc.PeerConnection{}, sessions: map[string]Session{}}
}

func (m *Manager) Close(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, pc := range m.peers {
		_ = pc.Close()
		delete(m.peers, id)
	}
	_ = ctx
}

func (m *Manager) CreateAnswer(sessionID string, offerSDP string) (Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	pc, err := m.api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return Session{}, err
	}

	_, err = pc.CreateDataChannel("ghostdrop", nil)
	if err != nil {
		_ = pc.Close()
		return Session{}, err
	}

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerSDP}); err != nil {
		_ = pc.Close()
		return Session{}, err
	}

	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		_ = pc.Close()
		return Session{}, err
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		_ = pc.Close()
		return Session{}, err
	}

	m.peers[sessionID] = pc
	out := Session{ID: sessionID, SDP: answer.SDP, Type: "answer"}
	m.sessions[sessionID] = out
	return out, nil
}
