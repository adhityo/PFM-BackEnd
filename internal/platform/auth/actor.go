// Package auth carries the authenticated actor, authentication/authorization
// middleware and a permission-aware router.
package auth

import (
	"context"
	"net/netip"

	"github.com/google/uuid"
)

// RoleAdmin is the super administrator role code; it holds every permission.
const RoleAdmin = "ADMIN"

// PermPIIRead allows reading unmasked PII (PRD §12.2).
const PermPIIRead = "pii:read"

// Actor is the authenticated user performing a request.
type Actor struct {
	UserID     int64
	UserUUID   uuid.UUID
	Username   string
	RoleID     *int64
	RoleUUID   *uuid.UUID // role as referenced from pfm_document (document rights)
	RoleCode   string
	ClientID   *int64     // client id in pfm_core (tenant filter of business data)
	ClientUUID *uuid.UUID // same client as referenced from pfm_security
	IP         *netip.Addr
	UserAgent  string
	RequestID  string

	perms PermissionSet
}

// PermissionSet is the effective permission list of a role. Version changes
// whenever the list changes, so clients know when to reload it.
type PermissionSet interface {
	Has(code string) bool
	Codes() []string // sorted
	Version() string
}

// AuditName is stored in created_by/updated_by/deleted_by columns.
func (a Actor) AuditName() string { return a.UserUUID.String() }

// IsAdmin reports whether the actor is a super administrator.
func (a Actor) IsAdmin() bool { return a.RoleCode == RoleAdmin }

// Can reports whether the actor holds a permission.
func (a Actor) Can(code string) bool {
	if a.IsAdmin() {
		return true
	}
	return a.perms != nil && a.perms.Has(code)
}

// ScopeClientUUID is ScopeClientID for data that references the client by
// UUID (users in pfm_security).
func (a Actor) ScopeClientUUID() *uuid.UUID {
	if a.IsAdmin() {
		return nil
	}
	return a.ClientUUID
}

// ScopeClientID returns the tenant filter for queries: nil means global access.
func (a Actor) ScopeClientID() *int64 {
	if a.IsAdmin() {
		return nil
	}
	return a.ClientID
}

// Permissions returns the effective permission codes (every catalog code for ADMIN).
func (a Actor) Permissions() []string {
	if a.perms == nil {
		return []string{}
	}
	return a.perms.Codes()
}

// PermissionsVersion identifies the current permission list (empty if none).
func (a Actor) PermissionsVersion() string {
	if a.perms == nil {
		return ""
	}
	return a.perms.Version()
}

// WithPermissions returns a copy of the actor bound to a permission set.
func (a Actor) WithPermissions(p PermissionSet) Actor {
	a.perms = p
	return a
}

type actorKey struct{}

// WithActor stores the actor in ctx.
func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom returns the actor stored in ctx.
func ActorFrom(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(actorKey{}).(Actor)
	return a, ok
}

// SystemActor is used by background jobs and seeding.
func SystemActor() Actor {
	return Actor{Username: "system", RoleCode: RoleAdmin}
}
