package router

import (
	"strings"
	"testing"
)

// PUT /me: users edit their own name and email; a new email needs the current
// password and the previous address is told about the change.
func TestUpdateOwnProfile(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	created := e.staffUser(admin)
	e.expect(e.do("POST", "/api/v1/auth/activate", "", map[string]string{"activation_key": created["activation_key"].(string),
		"new_password": "Pertama-Pass-123"}), 204, "activate")
	e.create(admin, "/users", map[string]any{"username": "siti", "email": "siti@example.test",
		"role_uuid": created["user"].(map[string]any)["role_uuid"], "status": "active"})
	budi, _ := e.login("budi", "Pertama-Pass-123")

	tag := e.expect(e.do("GET", "/api/v1/me", budi, nil), 200, "me").header.Get("ETag")
	if tag == "" {
		t.Fatal("GET /me must return an ETag")
	}
	put := func(body map[string]any, etag string) resp {
		if etag == "" {
			return e.do("PUT", "/api/v1/me", budi, body)
		}
		return e.do("PUT", "/api/v1/me", budi, body, "If-Match", etag)
	}
	e.expect(put(map[string]any{"first_name": "Budi S", "email": "budi@example.test"}, ""), 428, "If-Match required")
	e.expect(put(map[string]any{"email": "budi@example.test", "role_uuid": created["user"].(map[string]any)["role_uuid"]}, tag),
		400, "role is not self-service")

	r := e.expect(put(map[string]any{"first_name": "Budi Santoso", "email": "BUDI@example.test"}, tag), 200, "rename")
	if u := r.data()["user"].(map[string]any); u["first_name"] != "Budi Santoso" || u["email"] != "budi@example.test" {
		t.Fatalf("profile after rename: %v", u)
	}
	e.expect(put(map[string]any{"first_name": "Lagi", "email": "budi@example.test"}, tag), 412, "stale ETag")
	tag = r.header.Get("ETag")

	sent := len(e.mails())
	change := map[string]any{"first_name": "Budi Santoso", "email": "budi.baru@example.test"}
	if got := errorFields(e.expect(put(change, tag), 422, "email without password")); len(got) != 1 || got[0] != "current_password:required" {
		t.Fatalf("missing password: %v", got)
	}
	change["current_password"] = "Salah-Pass-12345"
	if got := errorFields(e.expect(put(change, tag), 422, "wrong password")); len(got) != 1 || got[0] != "current_password:match" {
		t.Fatalf("wrong password: %v", got)
	}
	change["email"] = "siti@example.test"
	change["current_password"] = "Pertama-Pass-123"
	e.expect(put(change, tag), 409, "email of another account")

	change["email"] = "budi.baru@example.test"
	r = e.expect(put(change, tag), 200, "change email")
	if u := r.data()["user"].(map[string]any); u["email"] != "budi.baru@example.test" {
		t.Fatalf("profile after email change: %v", u)
	}
	mails := e.mails()
	if len(mails) != sent+1 {
		t.Fatalf("expected one notification, got %d new emails", len(mails)-sent)
	}
	m := mails[len(mails)-1]
	if m.to != "budi@example.test" || m.subject != "Email akun PFM Anda telah diganti" || !strings.Contains(m.text, "b***@example.test") ||
		strings.Contains(m.text, "budi.baru@example.test") {
		t.Fatalf("notification to the old address (new address masked): %+v", m)
	}
	var audits int
	if err := e.secPool.QueryRow(t.Context(), "SELECT count(*) FROM audit_outbox WHERE log_action = 'app_user.update_profile'").Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 2 {
		t.Fatalf("profile updates audited = %d", audits)
	}
	e.login("budi.baru@example.test", "Pertama-Pass-123")
}
