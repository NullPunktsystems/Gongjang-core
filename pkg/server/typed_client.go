package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/NullPunktsystems/Gongjang-core/pkg/vault"
)

// TypedProjectSnapshot pairs a wire ProjectSnapshot with its JSON-decoded domain document.
type TypedProjectSnapshot[Doc any] struct {
	ProjectSnapshot
	Model *Doc `json:"model,omitempty"`
}

// TypedCreateProjectRequest is a typed payload for creating a project with a domain document.
type TypedCreateProjectRequest[Doc any] struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Template    string `json:"template,omitempty"`
	Description string `json:"description,omitempty"`
	Model       *Doc   `json:"model,omitempty"`
}

// TypedCreateCommitRequest is a typed payload for pushing a snapshot or command commit.
type TypedCreateCommitRequest[Doc any] struct {
	Branch   string           `json:"branch"`
	ParentID string           `json:"parent_id,omitempty"`
	Message  string           `json:"message"`
	Snapshot *Doc             `json:"snapshot,omitempty"`
	Command  *CommandEnvelope `json:"command,omitempty"`
}

// TypedClient wraps *Client with generic JSON marshaling/unmarshaling for a
// domain document type Doc and an encrypted project bundle type Bundle.
type TypedClient[Doc, Bundle any] struct {
	*Client
}

// NewTypedClient wraps an existing *Client in a TypedClient[Doc, Bundle].
func NewTypedClient[Doc, Bundle any](base *Client) *TypedClient[Doc, Bundle] {
	return &TypedClient[Doc, Bundle]{Client: base}
}

func decodeTypedSnapshot[Doc any](snap *ProjectSnapshot) *TypedProjectSnapshot[Doc] {
	if snap == nil {
		return nil
	}
	out := &TypedProjectSnapshot[Doc]{ProjectSnapshot: *snap}
	if len(snap.Document) > 0 {
		var doc Doc
		if err := json.Unmarshal(snap.Document, &doc); err == nil {
			out.Model = &doc
		}
	}
	return out
}

// CreateProject creates a new project on the server from a template or typed Doc.
func (c *TypedClient[Doc, Bundle]) CreateProject(ctx context.Context, req TypedCreateProjectRequest[Doc]) (*TypedProjectSnapshot[Doc], error) {
	if c == nil || c.Client == nil {
		return nil, errors.New("server: nil client")
	}
	coreReq := CreateProjectRequest{
		ID:          req.ID,
		Name:        req.Name,
		Template:    req.Template,
		Description: req.Description,
	}
	if req.Model != nil {
		raw, err := json.Marshal(req.Model)
		if err != nil {
			return nil, fmt.Errorf("server: marshal document: %w", err)
		}
		coreReq.Document = raw
	}
	snap, err := c.Client.CreateProject(ctx, coreReq)
	if err != nil {
		return nil, err
	}
	return decodeTypedSnapshot[Doc](snap), nil
}

// GetSnapshot retrieves the current project snapshot and decodes its Doc.
func (c *TypedClient[Doc, Bundle]) GetSnapshot(ctx context.Context, projectID string) (*TypedProjectSnapshot[Doc], error) {
	if c == nil || c.Client == nil {
		return nil, errors.New("server: nil client")
	}
	snap, err := c.Client.GetSnapshot(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return decodeTypedSnapshot[Doc](snap), nil
}

// GetProject is an alias for GetSnapshot.
func (c *TypedClient[Doc, Bundle]) GetProject(ctx context.Context, projectID string) (*TypedProjectSnapshot[Doc], error) {
	return c.GetSnapshot(ctx, projectID)
}

// PushCommit pushes a typed Doc snapshot or command commit to a project branch.
func (c *TypedClient[Doc, Bundle]) PushCommit(ctx context.Context, projectID string, req TypedCreateCommitRequest[Doc]) (*CreateCommitResponse, error) {
	if c == nil || c.Client == nil {
		return nil, errors.New("server: nil client")
	}
	coreReq := CreateCommitRequest{
		Branch:   req.Branch,
		ParentID: req.ParentID,
		Message:  req.Message,
		Command:  req.Command,
	}
	if req.Snapshot != nil {
		raw, err := json.Marshal(req.Snapshot)
		if err != nil {
			return nil, fmt.Errorf("server: marshal snapshot: %w", err)
		}
		coreReq.Snapshot = raw
	}
	return c.Client.PushCommit(ctx, projectID, coreReq)
}

func marshalTypedBundle[Bundle any](bundle *Bundle) ([]byte, error) {
	if bundle == nil {
		return nil, errors.New("server: nil bundle")
	}
	return json.Marshal(bundle)
}

func unmarshalTypedBundle[Bundle any](plain []byte) (*Bundle, error) {
	var b Bundle
	if err := json.Unmarshal(plain, &b); err != nil {
		return nil, fmt.Errorf("server: decode bundle: %w", err)
	}
	return &b, nil
}

// CreateEncryptedVault seals bundle client-side with password and uploads the opaque blob.
func (c *TypedClient[Doc, Bundle]) CreateEncryptedVault(ctx context.Context, bundle *Bundle, password string) (*BlindVaultSummary, error) {
	if c == nil || c.Client == nil {
		return nil, errors.New("server: nil client")
	}
	raw, err := marshalTypedBundle(bundle)
	if err != nil {
		return nil, err
	}
	return c.Client.CreateEncryptedVault(ctx, raw, password)
}

// CreateEncryptedVaultWithSecret seals bundle client-side with secret and uploads the opaque blob.
func (c *TypedClient[Doc, Bundle]) CreateEncryptedVaultWithSecret(ctx context.Context, bundle *Bundle, secret *vault.SecretBuf) (*BlindVaultSummary, error) {
	if c == nil || c.Client == nil {
		return nil, errors.New("server: nil client")
	}
	raw, err := marshalTypedBundle(bundle)
	if err != nil {
		return nil, err
	}
	return c.Client.CreateEncryptedVaultWithSecret(ctx, raw, secret)
}

// UpdateEncryptedVault seals bundle client-side with password and replaces vaultID using OCC.
func (c *TypedClient[Doc, Bundle]) UpdateEncryptedVault(ctx context.Context, vaultID string, expectedRev int64, bundle *Bundle, password string) (*BlindVaultSummary, error) {
	if c == nil || c.Client == nil {
		return nil, errors.New("server: nil client")
	}
	raw, err := marshalTypedBundle(bundle)
	if err != nil {
		return nil, err
	}
	return c.Client.UpdateEncryptedVault(ctx, vaultID, expectedRev, raw, password)
}

// UpdateEncryptedVaultWithSecret seals bundle client-side with secret and replaces vaultID using OCC.
func (c *TypedClient[Doc, Bundle]) UpdateEncryptedVaultWithSecret(ctx context.Context, vaultID string, expectedRev int64, bundle *Bundle, secret *vault.SecretBuf) (*BlindVaultSummary, error) {
	if c == nil || c.Client == nil {
		return nil, errors.New("server: nil client")
	}
	raw, err := marshalTypedBundle(bundle)
	if err != nil {
		return nil, err
	}
	return c.Client.UpdateEncryptedVaultWithSecret(ctx, vaultID, expectedRev, raw, secret)
}

// LoadEncryptedVault downloads vaultID and decrypts it client-side into a *Bundle.
func (c *TypedClient[Doc, Bundle]) LoadEncryptedVault(ctx context.Context, vaultID, password string) (*Bundle, int64, error) {
	if c == nil || c.Client == nil {
		return nil, 0, errors.New("server: nil client")
	}
	plain, rev, err := c.Client.LoadEncryptedVault(ctx, vaultID, password)
	if err != nil {
		return nil, 0, err
	}
	b, err := unmarshalTypedBundle[Bundle](plain)
	if err != nil {
		return nil, 0, err
	}
	return b, rev, nil
}

// LoadEncryptedVaultWithSecret downloads vaultID and decrypts it client-side using secret.
func (c *TypedClient[Doc, Bundle]) LoadEncryptedVaultWithSecret(ctx context.Context, vaultID string, secret *vault.SecretBuf) (*Bundle, int64, error) {
	if c == nil || c.Client == nil {
		return nil, 0, errors.New("server: nil client")
	}
	plain, rev, err := c.Client.LoadEncryptedVaultWithSecret(ctx, vaultID, secret)
	if err != nil {
		return nil, 0, err
	}
	b, err := unmarshalTypedBundle[Bundle](plain)
	if err != nil {
		return nil, 0, err
	}
	return b, rev, nil
}
