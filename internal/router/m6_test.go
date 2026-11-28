package router

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"pfm-backend/internal/platform/database"
	"pfm-backend/internal/service"
)

func (e *env) secUUID(q string, args ...any) string {
	e.t.Helper()
	var id string
	if err := e.secPool.QueryRow(context.Background(), q, args...).Scan(&id); err != nil {
		e.t.Fatal(q, err)
	}
	return id
}

func (e *env) userUUID(username string) string {
	return e.secUUID("SELECT uuid::text FROM app_user WHERE username = $1", username)
}

// Tasks belong to a client; assignees are users of that client (or global),
// and see their assignments through /me/tasks without task:read.
func TestTasksAndMyTasks(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	ca := e.create(admin, "/clients", map[string]any{"client_name": "PT A", "client_code": "PA"})["uuid"].(string)
	cb := e.create(admin, "/clients", map[string]any{"client_name": "PT B", "client_code": "PB"})["uuid"].(string)
	userA := e.userWith(admin, "STAF-A", "staf.a", "StafA-Pass-12345", ca, "client:read")
	e.userWith(admin, "STAF-B", "staf.b", "StafB-Pass-12345", cb, "task:read")
	global := e.userWith(admin, "STAF-G", "staf.g", "StafG-Pass-12345", "", "task:read")

	e.expect(e.do("POST", "/api/v1/tasks", admin, map[string]any{"task_subject": "X", "client_uuid": ca,
		"task_start_date": "2026-12-10", "task_end_date": "2026-12-01"}), 422, "end before start")
	task := e.create(admin, "/tasks", map[string]any{"task_subject": "Lengkapi dokumen investor", "client_uuid": ca,
		"priority_level": 3, "task_start_date": "2026-11-28", "task_end_date": "2026-12-05"})
	if task["status"] != "open" || task["client_name"] != "PT A" {
		t.Fatalf("task: %v", task)
	}
	assign := func(taskUUID any, user string) resp {
		return e.do("POST", "/api/v1/task-assignments", admin, map[string]any{"task_uuid": taskUUID, "user_uuid": e.userUUID(user)})
	}
	if got := errorFields(e.expect(assign(task["uuid"], "staf.b"), 422, "user of another client")); len(got) != 1 || got[0] != "user_uuid:same_client" {
		t.Fatalf("other client user: %v", got)
	}
	mine := e.expect(assign(task["uuid"], "staf.a"), 201, "same client").data()
	e.expect(assign(task["uuid"], "staf.g"), 201, "global user")
	e.expect(assign(task["uuid"], "staf.a"), 409, "assigned twice")
	internal := e.create(admin, "/tasks", map[string]any{"task_subject": "Internal"})
	e.expect(assign(internal["uuid"], "staf.a"), 422, "client user on an internal task")

	list := e.expect(e.do("GET", "/api/v1/me/tasks", userA, nil), 200, "my tasks")
	tasks := items(list)
	if len(tasks) != 1 || tasks[0]["task_subject"] != "Lengkapi dokumen investor" || tasks[0]["assignment_status"] != "assigned" ||
		tasks[0]["client_name"] != "PT A" || tasks[0]["task_end_date"] != "2026-12-05" {
		t.Fatalf("my tasks: %v", tasks)
	}
	done := "/api/v1/me/task-assignments/" + mine["uuid"].(string) + "/done"
	e.expect(e.do("POST", done, global, map[string]any{}), 404, "someone else's assignment")
	e.expect(e.do("POST", done, userA, map[string]any{"notes": "Selesai"}), 204, "complete")
	e.expect(e.do("POST", done, userA, nil), 409, "complete twice")
	if s := items(e.expect(e.do("GET", "/api/v1/me/tasks?status=done", userA, nil), 200, "done tasks"))[0]["assignment_status"]; s != "done" {
		t.Fatalf("assignment status = %v", s)
	}

	taskPath := "/tasks/" + task["uuid"].(string)
	st := e.expect(e.do("POST", "/api/v1"+taskPath+"/status", admin, map[string]any{"status": "in_progress"},
		"If-Match", e.etag(admin, taskPath)), 200, "task status").data()
	if st["status"] != "in_progress" {
		t.Fatalf("task status: %v", st)
	}
	e.expect(e.do("POST", "/api/v1"+taskPath+"/status", admin, map[string]any{"status": "in_progress"},
		"If-Match", e.etag(admin, taskPath)), 409, "same status")
	staffB, _ := e.login("staf.b", "StafB-Pass-12345")
	e.expect(e.do("GET", "/api/v1"+taskPath, staffB, nil), 404, "other client's task")
}

// Documents: permission + role rights on the category (overridable per
// document) + client scope; changes are kept in the history.
func TestDocumentsAndRights(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	ca := e.create(admin, "/clients", map[string]any{"client_name": "PT A", "client_code": "PA"})["uuid"].(string)
	cb := e.create(admin, "/clients", map[string]any{"client_name": "PT B", "client_code": "PB"})["uuid"].(string)
	cat := e.create(admin, "/document-categories", map[string]any{"document_category_name": "Identitas", "document_category_code": "KTP"})["uuid"]
	invA := e.create(admin, "/investors", map[string]any{"investor_name": "Investor A", "client_uuid": ca})["uuid"]
	invB := e.create(admin, "/investors", map[string]any{"investor_name": "Investor B", "client_uuid": cb})["uuid"]
	perms := []string{"document:read", "document:create", "document:update", "document:delete", "investor:read",
		"document_data_history:read", "file_object:create"}
	staff := e.userWith(admin, "DOC-STAF", "doc.staf", "DocStaf-Pass-123", ca, perms...)
	other := e.userWith(admin, "DOC-OTHER", "doc.other", "DocOther-Pass-12", cb, perms...)
	pdf := []byte("%PDF-1.7\n1 0 obj << /Type /Catalog >> endobj\n%%EOF")
	upload := func(token string) string {
		return e.expect(e.upload("/api/v1/files/documents", token, "document.document", "ktp.pdf", pdf), 201, "upload").data()["uuid"].(string)
	}
	body := func(file string, extra map[string]any) map[string]any {
		b := map[string]any{"document_name": "KTP", "document_category_uuid": cat, "document_file_uuid": file}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}

	e.expect(e.do("POST", "/api/v1/documents", staff, body(upload(staff), map[string]any{"investor_uuid": invA})), 403, "no category right")
	for _, role := range []string{"DOC-STAF", "DOC-OTHER"} {
		e.create(admin, "/document-category-authorizations", map[string]any{"document_category_uuid": cat, "role_uuid": e.roleUUID(role),
			"read_auth": true, "create_auth": true, "download_auth": true})
	}
	e.expect(e.do("POST", "/api/v1/documents", staff, body(upload(staff), map[string]any{"investor_uuid": invB})), 422, "owner of another client")
	e.expect(e.do("POST", "/api/v1/documents", staff, body(upload(staff), map[string]any{"investor_uuid": invA, "bond_uuid": invA})), 422, "two owners")
	doc := e.expect(e.do("POST", "/api/v1/documents", staff, body(upload(staff), map[string]any{"investor_uuid": invA})), 201, "create").data()
	rights := doc["rights"].(map[string]any)
	if doc["client_uuid"] != ca || doc["document_category_name"] != "Identitas" || doc["status"] != "active" ||
		rights["read"] != true || rights["update"] != false || rights["delete"] != false || rights["download"] != true {
		t.Fatalf("document: %v", doc)
	}
	docPath := "/documents/" + doc["uuid"].(string)
	if n := len(items(e.expect(e.do("GET", "/api/v1/documents", staff, nil), 200, "list"))); n != 1 {
		t.Fatalf("staff sees %d documents", n)
	}
	e.expect(e.do("GET", "/api/v1"+docPath, other, nil), 404, "other client")
	if n := len(items(e.expect(e.do("GET", "/api/v1/documents", other, nil), 200, "other list"))); n != 0 {
		t.Fatalf("other client sees %d documents", n)
	}
	e.expect(e.do("GET", "/api/v1"+docPath+"/download", staff, nil), 302, "download")

	rename := body(doc["file"].(map[string]any)["uuid"].(string), map[string]any{"document_name": "KTP terbaru"})
	e.expect(e.do("PUT", "/api/v1"+docPath, staff, rename, "If-Match", e.etag(staff, docPath)), 403, "no update right")
	e.create(admin, "/document-authorizations", map[string]any{"document_uuid": doc["uuid"], "role_uuid": e.roleUUID("DOC-STAF"),
		"read_auth": true, "update_auth": true, "download_auth": true})
	upd := e.expect(e.do("PUT", "/api/v1"+docPath, staff, rename, "If-Match", e.etag(staff, docPath)), 200, "update via document right").data()
	if upd["document_name"] != "KTP terbaru" || upd["rights"].(map[string]any)["update"] != true {
		t.Fatalf("updated document: %v", upd)
	}
	moved := body(doc["file"].(map[string]any)["uuid"].(string), map[string]any{"client_uuid": cb})
	e.expect(e.do("PUT", "/api/v1"+docPath, staff, moved, "If-Match", e.etag(staff, docPath)), 409, "client is fixed")
	hist := items(e.expect(e.do("GET", "/api/v1"+docPath+"/document-data-histories", staff, nil), 200, "history"))
	if len(hist) != 1 || hist[0]["previous_document_name"] != "KTP" || hist[0]["document_name"] != "KTP terbaru" {
		t.Fatalf("history: %v", hist)
	}

	e.expect(e.do("DELETE", "/api/v1"+docPath, staff, nil, "If-Match", e.etag(staff, docPath)), 403, "no delete right")
	task := e.create(admin, "/tasks", map[string]any{"task_subject": "Verifikasi", "client_uuid": ca})
	e.create(admin, "/task-documents", map[string]any{"task_uuid": task["uuid"], "document_category_uuid": cat, "document_uuid": doc["uuid"]})
	e.expect(e.do("DELETE", "/api/v1"+docPath, admin, nil, "If-Match", e.etag(admin, docPath)), 409, "used by a task")
}

var reToken = regexp.MustCompile(`token=([A-Za-z0-9%_\-.~]+)`)

func (e *env) coreMails() []queuedMail {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), "SELECT recipient, subject, body_text, COALESCE(body_html, '') FROM mail_outbox ORDER BY id")
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []queuedMail
	for rows.Next() {
		var m queuedMail
		_ = rows.Scan(&m.to, &m.subject, &m.text, &m.html)
		out = append(out, m)
	}
	return out
}

func tokenOf(t *testing.T, m queuedMail) string {
	t.Helper()
	g := reToken.FindStringSubmatch(m.text)
	if g == nil {
		t.Fatalf("email tanpa tautan: %q", m.text)
	}
	tok, err := url.QueryUnescape(g[1])
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// Newsletters go to every person of a type with an email in a client; each
// email has its own tracked download link.
func TestNewsletterSendAndTrackedDownload(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	ca := e.create(admin, "/clients", map[string]any{"client_name": "PT A", "client_code": "PA"})["uuid"].(string)
	cb := e.create(admin, "/clients", map[string]any{"client_name": "PT B", "client_code": "PB"})["uuid"].(string)
	e.create(admin, "/investors", map[string]any{"investor_name": "Budi <Investor>", "email": "budi@example.test", "client_uuid": ca})
	e.create(admin, "/investors", map[string]any{"investor_name": "Siti", "email": "siti@example.test", "client_uuid": ca})
	e.create(admin, "/investors", map[string]any{"investor_name": "Tanpa Email", "client_uuid": ca})
	pdf := []byte("%PDF-1.7\n1 0 obj << /Type /Catalog >> endobj\n%%EOF")
	file := e.expect(e.upload("/api/v1/files/documents", admin, "newsletter.document", "nl.pdf", pdf), 201, "pdf").data()["uuid"]
	nl := e.create(admin, "/newsletters", map[string]any{"newsletter_name": "Laporan November", "newsletter_code": "NL-11",
		"newsletter_date": "2026-11-27", "document_file_uuid": file})
	nlPath := "/newsletters/" + nl["uuid"].(string)
	send := func(client string) resp {
		return e.do("POST", "/api/v1"+nlPath+"/send", admin, map[string]any{"recipient_type": "INVESTOR", "client_uuid": client},
			"If-Match", e.etag(admin, nlPath))
	}
	e.expect(send(cb), 422, "no recipients in client B")
	if s := e.expect(send(ca), 200, "send").data()["status"]; s != "sent" {
		t.Fatalf("newsletter status = %v", s)
	}
	mails := e.coreMails()
	if len(mails) != 2 || mails[0].subject != "Laporan November" || !strings.Contains(mails[0].html, "Budi &lt;Investor&gt;") {
		t.Fatalf("emails: %+v", mails)
	}
	e.expect(send(ca), 409, "everyone already notified")
	e.expect(e.do("PUT", "/api/v1"+nlPath, admin, map[string]any{"newsletter_name": "Ganti", "newsletter_code": "NL-11"},
		"If-Match", e.etag(admin, nlPath)), 409, "sent newsletter is frozen")

	token := tokenOf(t, mails[0])
	e.expect(e.do("GET", "/api/v1/public/newsletters/download?token=salah", "", nil), 404, "bad token")
	e.expect(e.do("GET", "/api/v1/public/newsletters/download?token="+url.QueryEscape(token), "", nil), 302, "download")
	notes := items(e.expect(e.do("GET", "/api/v1"+nlPath+"/notifications", admin, nil), 200, "notifications"))
	var opened map[string]any
	for _, n := range notes {
		if n["recipient_email"] == "budi@example.test" {
			opened = n
		}
	}
	if len(notes) != 2 || opened == nil || opened["status"] != "opened" || opened["total_counter"] != float64(1) {
		t.Fatalf("notifications: %v", notes)
	}
	if n := e.scalar(t, "SELECT count(*)::text FROM notification_download_counter WHERE ip_address IS NOT NULL"); n != "1" {
		t.Fatalf("download rows = %s", n)
	}

	nPath := "/notifications/" + opened["uuid"].(string)
	e.expect(e.do("POST", "/api/v1"+nPath+"/resend", admin, nil, "If-Match", e.etag(admin, nPath)), 200, "resend")
	e.expect(e.do("GET", "/api/v1/public/newsletters/download?token="+url.QueryEscape(token), "", nil), 404, "old link after resend")
	mails = e.coreMails()
	e.expect(e.do("GET", "/api/v1/public/newsletters/download?token="+url.QueryEscape(tokenOf(t, mails[len(mails)-1])), "", nil), 302, "new link")

	// A custom HTML template (S3) with placeholders, sent to members.
	e.create(admin, "/members", map[string]any{"member_name": "Rina", "email": "rina@example.test", "client_uuid": ca, "status": 1})
	tpl := []byte(`<!doctype html><html><body><p>Yth {{nama}},</p><a href="{{tautan}}">Unduh {{newsletter}}</a></body></html>`)
	tplFile := e.expect(e.upload("/api/v1/files/documents", admin, "newsletter.email_template", "template.html", tpl), 201, "template").data()["uuid"]
	nl2 := e.create(admin, "/newsletters", map[string]any{"newsletter_name": "Info Peserta", "newsletter_code": "NL-12",
		"document_file_uuid":       e.expect(e.upload("/api/v1/files/documents", admin, "newsletter.document", "nl2.pdf", pdf), 201, "pdf2").data()["uuid"],
		"email_template_file_uuid": tplFile})
	nl2Path := "/newsletters/" + nl2["uuid"].(string)
	e.expect(e.do("POST", "/api/v1"+nl2Path+"/send", admin, map[string]any{"recipient_type": "MEMBER", "client_uuid": ca},
		"If-Match", e.etag(admin, nl2Path)), 200, "send to members")
	mails = e.coreMails()
	if last := mails[len(mails)-1]; last.to != "rina@example.test" || !strings.Contains(last.html, "Yth Rina,") ||
		!strings.Contains(last.html, "Unduh Info Peserta") || !strings.Contains(last.html, "/newsletter?token=") {
		t.Fatalf("templated email: %+v", last)
	}

	reader := e.userWith(admin, "NOTIF-B", "notif.b", "NotifB-Pass-1234", cb, "notification:read")
	if n := len(items(e.expect(e.do("GET", "/api/v1/notifications", reader, nil), 200, "client B notifications"))); n != 0 {
		t.Fatalf("client B sees %d notifications of client A", n)
	}
}

type failingSyncer struct{}

func (failingSyncer) Push(context.Context, string, string, []service.SyncItem) ([]service.SyncResult, error) {
	return nil, errors.New("remote 503")
}

// Synchronization: requests are queued, processed (dry-run) with one row per
// record, failed requests can be retried by global users.
func TestSynchronizationDryRun(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	ca := e.create(admin, "/clients", map[string]any{"client_name": "PT A", "client_code": "PA"})["uuid"].(string)
	e.create(admin, "/investors", map[string]any{"investor_name": "Budi", "client_uuid": ca})
	e.create(admin, "/investors", map[string]any{"investor_name": "Siti", "client_uuid": ca})
	e.expect(e.do("POST", "/api/v1/synchronization-requests", admin, map[string]any{"data_type": "SAHAM"}), 422, "unknown data type")
	e.expect(e.do("POST", "/api/v1/synchronization-requests", admin, map[string]any{"data_type": "INVESTOR",
		"destination": "http://169.254.169.254/"}), 400, "destination is not client input")
	req := e.create(admin, "/synchronization-requests", map[string]any{"data_type": "INVESTOR", "description": "Kirim investor"})
	if req["status"] != "pending" {
		t.Fatalf("request: %v", req)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	core := database.NewTxManager(e.pool)
	if n, err := service.NewSyncProcessor(core, service.DryRunSyncer{}, log).ProcessDue(context.Background()); err != nil || n != 1 {
		t.Fatalf("process: n=%d err=%v", n, err)
	}
	reqPath := "/synchronization-requests/" + req["uuid"].(string)
	done := e.expect(e.do("GET", "/api/v1"+reqPath, admin, nil), 200, "request").data()
	if done["status"] != "done" || done["total_synchronized_data"] != float64(2) || done["attempts"] != float64(1) {
		t.Fatalf("processed request: %v", done)
	}
	data := items(e.expect(e.do("GET", "/api/v1"+reqPath+"/synchronized-data", admin, nil), 200, "data"))
	if len(data) != 2 || data[0]["status"] != "dry_run" || !strings.Contains(string(mustJSON(t, data[0]["data_json"])), "investor_number") {
		t.Fatalf("synchronized data: %v", data)
	}
	if n := e.scalar(t, "SELECT count(*)::text FROM investor WHERE is_synchronized"); n != "0" {
		t.Fatal("dry-run must not mark records synchronized")
	}
	e.expect(e.do("PUT", "/api/v1"+reqPath, admin, map[string]any{"data_type": "INVESTOR"}, "If-Match", e.etag(admin, reqPath)), 409, "edit processed")
	e.expect(e.do("POST", "/api/v1"+reqPath+"/retry", admin, nil, "If-Match", e.etag(admin, reqPath)), 409, "retry a done request")

	failed := e.create(admin, "/synchronization-requests", map[string]any{"data_type": "MARKETING_AGENT"})
	if _, err := service.NewSyncProcessor(core, failingSyncer{}, log).ProcessDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	fPath := "/synchronization-requests/" + failed["uuid"].(string)
	f := e.expect(e.do("GET", "/api/v1"+fPath, admin, nil), 200, "failed").data()
	if f["status"] != "failed" || f["last_error"] != "remote 503" {
		t.Fatalf("failed request: %v", f)
	}
	scoped := e.userWith(admin, "SYNC-A", "sync.a", "SyncA-Pass-12345", ca, "synchronization_request:read",
		"synchronization_request:create", "synchronization_request:retry")
	e.expect(e.do("POST", "/api/v1/synchronization-requests", scoped, map[string]any{"data_type": "INVESTOR"}), 403, "client user")
	e.expect(e.do("POST", "/api/v1"+fPath+"/retry", scoped, nil, "If-Match", e.etag(admin, fPath)), 403, "client user retry")
	if s := e.expect(e.do("POST", "/api/v1"+fPath+"/retry", admin, nil, "If-Match", e.etag(admin, fPath)), 200, "retry").data()["status"]; s != "pending" {
		t.Fatalf("retried status = %v", s)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
