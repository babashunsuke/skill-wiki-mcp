package store

import (
	"context"

	"github.com/babashunsuke/skill-wiki-mcp/internal/ontology"
)

// GraphBackend is the storage interface the MCP tools, Web UI, and resolver
// use for the ontology and knowledge graph. *Store implements it on SQLite.
// An external triple store can be added by implementing the same interface;
// reasoning is pluggable separately through ontology.Reasoner.
type GraphBackend interface {
	LoadSchema(ctx context.Context) (*ontology.Schema, error)
	CreateProposal(ctx context.Context, p OntoProposal) (*OntoProposal, []string, error)
	GetProposal(ctx context.Context, id string, acl *ACL) (*OntoProposal, error)
	ListProposals(ctx context.Context, status string, acl *ACL, limit int) ([]OntoProposal, error)
	DecideProposal(ctx context.Context, id string, approve bool, reviewer, note string) (*OntoProposal, error)
	PublishOntology(ctx context.Context, publisher, note string, rollbackTo int) (*PublishResult, error)
	ListOntologyVersions(ctx context.Context) ([]OntologyVersion, error)
	OntologyImpact(ctx context.Context, term string, acl *ACL) (*TermImpact, error)

	LoadGraph(ctx context.Context, acl *ACL, workspace string, opt GraphLoadOptions) (*GraphView, error)
	GetEntity(ctx context.Context, id string, acl *ACL) (*GraphEntity, error)
	GetFact(ctx context.Context, id string, acl *ACL) (*GraphFact, error)
	ProposeFacts(ctx context.Context, workspace string, inputs []FactInput, creator string, acl *ACL) (*ProposeResult, error)
	ReviewFacts(ctx context.Context, ids []string, decision, verification, reviewer string) (string, int, error)
	ReviewEntity(ctx context.Context, id string, approve bool, reviewer string) error
	RunInference(ctx context.Context, workspace string, r ontology.Reasoner) (int, error)
	SyncSystemGraph(ctx context.Context, workspace string) ([]SyncResult, error)
	ImportGraphTurtle(ctx context.Context, workspace, src, creator string, acl *ACL) (*ImportReport, error)
}

var _ GraphBackend = (*Store)(nil)
