package service

import (
	"context"

	"github.com/google/uuid"
)

// FileOwner names the business rows that may hold a file uploaded for one
// purpose. Reading such a file requires <Table>:read and at least one
// referencing row visible to the actor (tenant scope), so file access follows
// access to the record (PRD §8.4).
type FileOwner struct {
	Table, Column string
	// Visible fails with ErrNotFound when the row is outside the actor's
	// scope; nil for shared data without scope.
	Visible func(ctx context.Context, rowUUID uuid.UUID) error
}

// FileOwners maps upload purposes (UploadPolicies) to their owning rows.
// Purposes of modules without API yet (document, newsletter) have no owner:
// only the uploader and global users with file_object:read can open them.
func FileOwners(d Deps) map[string]FileOwner {
	fees := visibleVia(AgentFeeTransactionResource(d).Store)
	return map[string]FileOwner{
		"configuration.qr_logo":    {Table: "configuration", Column: "qr_logo_file_uuid"},
		"member_document.document": {Table: "member_document", Column: "document_file_uuid", Visible: visibleVia(MemberDocumentResource(d).Store)},
		"payment_document.document": {Table: "payment_document", Column: "document_file_uuid",
			Visible: visibleVia(PaymentDocumentResource(d).Store)},
		"cash_settlement.document": {Table: "cash_settlement", Column: "document_file_uuid", Visible: visibleVia(CashSettlementResource(d).Store)},
		"investor_coupon_schedule.payment_document": {Table: "investor_coupon_schedule", Column: "payment_document_file_uuid",
			Visible: visibleVia(InvestorCouponScheduleResource(d).Store)},
		"agent_fee_transaction.payment_document": {Table: "agent_fee_transaction", Column: "payment_document_file_uuid", Visible: fees},
		"agent_fee_transaction.tax_document":     {Table: "agent_fee_transaction", Column: "tax_document_file_uuid", Visible: fees},
	}
}
