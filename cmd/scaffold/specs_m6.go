package main

// Tenant scope through the parent task or notification (M6).
const (
	scopeViaTask         = "(SELECT st.client_id FROM task st WHERE st.id = t.task_id)"
	scopeViaNotification = "(SELECT sn.client_id FROM notification sn WHERE sn.id = t.notification_id)"
)

var (
	taskStatus         = []string{"open", "in_progress", "done", "cancelled"}
	assignmentStatus   = []string{"assigned", "done"}
	taskDocumentStatus = []string{"pending", "submitted"}
	newsletterStatus   = []string{"draft", "sent"}
	notificationStatus = []string{"queued", "opened"}
	syncStatus         = []string{"pending", "processing", "done", "failed"}
	syncDataStatus     = []string{"dry_run", "sent", "failed"}
)

func init() {
	moduleSpecs["workflow"] = []*Spec{
		{Table: "task", Label: "tugas", Scope: "t.client_id", NestedUnder: []string{"client_id"},
			Required: []string{"task_subject"}, Check: "checkTask",
			Enum:   map[string][]string{"status": taskStatus},
			Search: []string{"task_subject"},
			Sorts:  []string{"task_start_date", "task_end_date", "priority_level"}, DefaultSort: "-created_at",
			Validate: map[string]string{"priority_level": "min=1,max=3"}},
		{Table: "task_assignment", Label: "penugasan tugas", Scope: scopeViaTask, NestedUnder: []string{"task_id"},
			Required: []string{"task_id", "user_uuid"}, Check: "checkTaskAssignment",
			Enum: map[string][]string{"status": assignmentStatus}},
		{Table: "task_document", Label: "dokumen tugas", Scope: scopeViaTask, NestedUnder: []string{"task_id"},
			Required: []string{"task_id", "document_category_id"}, Check: "checkTaskDocument", AfterWrite: "refreshTaskDocumentStatus",
			Enum: map[string][]string{"status": taskDocumentStatus}},
		{Table: "newsletter", Label: "newsletter", Required: []string{"newsletter_name", "newsletter_code"},
			Check: "checkNewsletter", CheckDelete: "checkNewsletterDelete",
			Enum:   map[string][]string{"status": newsletterStatus},
			Files:  map[string]string{"document_file_uuid": "newsletter.document", "email_template_file_uuid": "newsletter.email_template"},
			Search: []string{"newsletter_name", "newsletter_code"},
			Sorts:  []string{"newsletter_date", "newsletter_code"}, DefaultSort: "-newsletter_date"},
		{Table: "notification", Label: "notifikasi", Kind: "read", Scope: "t.client_id", NestedUnder: []string{"newsletter_id"},
			Enum: map[string][]string{"status": notificationStatus}, PII: []string{"recipient_email", "recipient_handphone"},
			Exclude: []string{"tracking_token_hash"}, Search: []string{"recipient_name"}},
		{Table: "notification_download_counter", Label: "unduhan notifikasi", Kind: "read", Scope: scopeViaNotification,
			NestedUnder: []string{"notification_id"}, PII: []string{"ip_address"}},
	}
	moduleSpecs["integration"] = []*Spec{
		{Table: "synchronization_request", Label: "permintaan sinkronisasi", Required: []string{"data_type"},
			Check: "checkSyncRequest", CheckDelete: "checkSyncRequestDelete",
			Enum: map[string][]string{"status": syncStatus},
			// destination comes from configuration.proxy_api_url, never from the client (no SSRF target).
			ReadOnly:    []string{"destination", "total_synchronized_data", "attempts", "last_error", "processed_at"},
			Validate:    map[string]string{"data_type": "oneof=INVESTOR MARKETING_AGENT BOND BOND_TRADE", "synchronization_type": "oneof=PUSH"},
			DefaultSort: "-created_at"},
		{Table: "synchronized_data", Label: "data sinkronisasi", Kind: "read", NestedUnder: []string{"synchronization_request_id"},
			Enum: map[string][]string{"status": syncDataStatus}, Search: []string{"data_name", "data_number"}},
	}
}

// Document tables live in pfm_document; the client is referenced by UUID.
const scopeViaDocument = "(SELECT sd.client_uuid FROM document sd WHERE sd.id = t.document_id)"

func init() {
	moduleSpecs["document"] = []*Spec{
		// Rights of a role on a category (shared: no client scope, global users only).
		{Table: "document_category_authorization_table", DB: "document", Label: "hak kategori dokumen",
			Path: "/document-category-authorizations", Required: []string{"document_category_uuid", "role_uuid"},
			Check: "checkDocumentCategoryAuthorization", DefaultSort: "-created_at",
			Validate: map[string]string{"status": "max=1"}},
		// Rights of a role on one document; override the category rights.
		{Table: "document_authorization_table", DB: "document", Label: "hak dokumen", Scope: scopeViaDocument,
			Path: "/document-authorizations", NestedUnder: []string{"document_id"}, Required: []string{"document_id", "role_uuid"},
			Check: "checkDocumentAuthorization", DefaultSort: "-created_at",
			Validate: map[string]string{"status": "max=1"}},
		{Table: "document_data_history", DB: "document", Label: "riwayat dokumen", Kind: "read", Scope: scopeViaDocument,
			Path: "/document-data-histories", NestedUnder: []string{"document_id"}, DefaultSort: "-created_at"},
	}
}
