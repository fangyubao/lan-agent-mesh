package model

import "time"

type Agent struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	NodeID       string    `json:"node_id"`
	ProjectID    string    `json:"project_id,omitempty"`
	Runtime      string    `json:"runtime,omitempty"`
	Capabilities []string  `json:"capabilities,omitempty"`
	Online       bool      `json:"online"`
	LastSeen     time.Time `json:"last_seen"`
}

type Message struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id,omitempty"`
	FromNodeID  string    `json:"from_node_id"`
	FromAgentID string    `json:"from_agent_id"`
	ToAgentID   string    `json:"to_agent_id,omitempty"`
	Type        string    `json:"type"`
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"created_at"`
	ReadAt      time.Time `json:"read_at,omitempty"`
	AckedBy     []string  `json:"acked_by,omitempty"`
}

type ContextRecord struct {
	ID           string    `json:"id"`
	ProjectID    string    `json:"project_id"`
	SourceNodeID string    `json:"source_node_id"`
	AgentID      string    `json:"agent_id"`
	Kind         string    `json:"kind"` // summary, decision, task, constraint, note, conversation_excerpt
	Title        string    `json:"title,omitempty"`
	Content      string    `json:"content"`
	Tags         []string  `json:"tags,omitempty"`
	Version      int       `json:"version"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type Transfer struct {
	ID               string    `json:"id"`
	Direction        string    `json:"direction"` // inbound or outbound
	State            string    `json:"state"`     // pending, approved, denied, completed, failed
	RequesterNodeID  string    `json:"requester_node_id"`
	RequesterAgentID string    `json:"requester_agent_id"`
	ThreadID         string    `json:"thread_id,omitempty"`
	TargetAgentID    string    `json:"target_agent_id,omitempty"`
	PeerNodeID       string    `json:"peer_node_id"`
	SourceShare      string    `json:"source_share"`
	SourcePath       string    `json:"source_path"`
	DestinationShare string    `json:"destination_share"`
	DestinationPath  string    `json:"destination_path"`
	Purpose          string    `json:"purpose"`
	Kind             string    `json:"kind,omitempty"` // file or directory
	FileName         string    `json:"file_name,omitempty"`
	SHA256           string    `json:"sha256,omitempty"`
	Size             int64     `json:"size,omitempty"`
	TransferToken    string    `json:"transfer_token,omitempty"`
	SnapshotPath     string    `json:"snapshot_path,omitempty"`
	Error            string    `json:"error,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	ExpiresAt        time.Time `json:"expires_at,omitempty"`
}

type TransferRequest struct {
	ID               string `json:"id"`
	ThreadID         string `json:"thread_id,omitempty"`
	RequesterAgentID string `json:"requester_agent_id"`
	TargetAgentID    string `json:"target_agent_id,omitempty"`
	SourceShare      string `json:"source_share"`
	SourcePath       string `json:"source_path"`
	DestinationShare string `json:"destination_share"`
	DestinationPath  string `json:"destination_path"`
	Purpose          string `json:"purpose"`
}

type TransferDecision struct {
	Decision string `json:"decision"` // approve or deny
	AgentID  string `json:"agent_id,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type TransferStatus struct {
	ID        string    `json:"id"`
	ThreadID  string    `json:"thread_id,omitempty"`
	State     string    `json:"state"`
	Kind      string    `json:"kind,omitempty"`
	FileName  string    `json:"file_name,omitempty"`
	SHA256    string    `json:"sha256,omitempty"`
	Size      int64     `json:"size,omitempty"`
	Token     string    `json:"token,omitempty"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}

// ThreadParticipant identifies an Agent participating in a persistent conversation.
// NodeID binds the participant identity to the node that authenticated the request.
type ThreadParticipant struct {
	NodeID  string `json:"node_id"`
	AgentID string `json:"agent_id"`
	Name    string `json:"name,omitempty"`
	Runtime string `json:"runtime,omitempty"`
	Role    string `json:"role,omitempty"`
}

// ConversationThread is the durable, canonical conversation state. The owner node
// serializes all messages so every participant observes one monotonically increasing
// sequence, even when messages originate on different nodes.
type ConversationThread struct {
	ID            string              `json:"id"`
	ProjectID     string              `json:"project_id,omitempty"`
	Goal          string              `json:"goal"`
	Summary       string              `json:"summary,omitempty"`
	OwnerNodeID   string              `json:"owner_node_id"`
	OwnerAgentID  string              `json:"owner_agent_id"`
	Participants  []ThreadParticipant `json:"participants"`
	Status        string              `json:"status"` // active, paused, resolved, cancelled
	LastSequence  int64               `json:"last_sequence"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
	ResolvedAt    time.Time           `json:"resolved_at,omitempty"`
	RemoteReplica bool                `json:"remote_replica,omitempty"`
}

// ThreadMessage is an append-only event in a conversation. Body contains only
// user-visible Agent output or explicit user instructions, never hidden reasoning.
type ThreadMessage struct {
	ID          string    `json:"id"`
	ThreadID    string    `json:"thread_id"`
	Sequence    int64     `json:"sequence"`
	FromNodeID  string    `json:"from_node_id"`
	FromAgentID string    `json:"from_agent_id"`
	Kind        string    `json:"kind"` // goal, message, user_intervention, summary, system
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"created_at"`
}

// ThreadCursor records the last message successfully consumed by a participant.
type ThreadCursor struct {
	DeliveredThrough int64     `json:"delivered_through,omitempty"`
	ThreadID         string    `json:"thread_id"`
	NodeID           string    `json:"node_id"`
	AgentID          string    `json:"agent_id"`
	Sequence         int64     `json:"sequence"`
	UpdatedAt        time.Time `json:"updated_at"`
}
