package router

import (
	"context"
	"testing"
)

// Security findings A1–A10 (docs: 03-temuan-dan-keputusan-terbuka.md). Each
// test stays below the auth rate limit (10 requests/minute).

// A1: an administrative lock survives forgot-password and password resets.
func TestAdminLockSurvivesPasswordReset(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	created := e.staffUser(admin)
	uPath := "/users/" + created["user"].(map[string]any)["uuid"].(string)
	e.expect(e.do("POST", "/api/v1/auth/activate", "", map[string]string{"activation_key": created["activation_key"].(string),
		"new_password": "Pertama-Pass-123"}), 204, "activate")
	e.expect(e.do("POST", "/api/v1"+uPath+"/lock", admin, nil, "If-Match", e.etag(admin, uPath)), 200, "lock")

	sent := len(e.mails())
	e.expect(e.do("POST", "/api/v1/auth/forgot-password", "", map[string]string{"email": "budi@example.test"}), 204, "forgot")
	if n := len(e.mails()); n != sent {
		t.Fatal("akun yang dikunci admin tidak boleh menerima tautan lupa password")
	}
	e.expect(e.do("POST", "/api/v1"+uPath+"/reset-password", admin, nil, "If-Match", e.etag(admin, uPath)), 200, "admin reset")
	mails := e.mails()
	_, key := linkKey(t, mails[len(mails)-1])
	e.expect(e.do("POST", "/api/v1/auth/activate", "", map[string]string{"activation_key": key, "new_password": "Kedua-Pass-12345"}), 204, "set password")
	e.expect(e.do("POST", "/api/v1/auth/login", "", map[string]string{"login": "budi", "password": "Kedua-Pass-12345"}), 401, "still locked")
	e.expect(e.do("POST", "/api/v1"+uPath+"/unlock", admin, nil, "If-Match", e.etag(admin, uPath)), 200, "unlock")
	e.login("budi", "Kedua-Pass-12345")
}

// A2 + A5: the ADMIN role is managed by ADMIN only; roles and shared
// reference data are managed by global users only.
func TestRolesAndSharedDataAreGlobal(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	var adminRole string
	if err := e.secPool.QueryRow(context.Background(), "SELECT uuid::text FROM role WHERE role_code = 'ADMIN'").Scan(&adminRole); err != nil {
		t.Fatal(err)
	}
	rolePath := "/roles/" + adminRole
	manager := e.userWith(admin, "ROLE-MGR", "role.mgr", "RoleMgr-Pass-123", "", "role:read", "role:update")
	e.expect(e.do("PUT", "/api/v1"+rolePath, manager, map[string]any{"role_code": "ADMIN", "role_name": "Diambil alih", "status": "active"},
		"If-Match", e.etag(admin, rolePath)), 403, "rename ADMIN role")

	client := e.create(admin, "/clients", map[string]any{"client_name": "Client A", "client_code": "CA"})["uuid"].(string)
	scoped := e.userWith(admin, "CLIENT-OPS", "client.ops", "ClientOps-Pass-123", client, "role:read", "role:create",
		"bank:read", "bank:create")
	e.expect(e.do("POST", "/api/v1/roles", scoped, map[string]any{"role_code": "X", "role_name": "X", "status": "active"}), 403, "client user creates role")
	r := e.expect(e.do("POST", "/api/v1/banks", scoped, map[string]any{"bank_name": "Bank Client"}), 403, "client user writes shared data")
	if r.errCode() != "FORBIDDEN" {
		t.Fatalf("shared data: %s", r.raw)
	}
	e.expect(e.do("GET", "/api/v1/banks", scoped, nil), 200, "client user reads shared data")
}

// A5: investors and agents belong to one client; a subscription or fee links
// parties of the bond's client only.
func TestClientScopedBondParties(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	ca := e.create(admin, "/clients", map[string]any{"client_name": "Emiten A", "client_code": "EA"})["uuid"].(string)
	cb := e.create(admin, "/clients", map[string]any{"client_name": "Emiten B", "client_code": "EB"})["uuid"].(string)
	bond := e.create(admin, "/bonds", map[string]any{"bond_name": "Obligasi A", "bond_code": "BNDA", "issuance_date": "2026-01-01",
		"maturity_date": "2027-01-01", "coupon": "10", "coupon_payment_periode": 90, "minimum_denomination": "1000000", "client_uuid": ca})
	bondPath := "/bonds/" + bond["uuid"].(string)
	e.act(admin, bondPath, "generate-coupon-schedule", 200)
	e.act(admin, bondPath, "offer", 200)
	invA := e.create(admin, "/investors", map[string]any{"investor_name": "Investor A", "client_uuid": ca})
	invB := e.create(admin, "/investors", map[string]any{"investor_name": "Investor B", "client_uuid": cb})
	agentB := e.create(admin, "/marketing-agents", map[string]any{"marketing_agent_name": "Agen B", "client_uuid": cb})
	e.create(admin, "/bank-accounts", map[string]any{"bank_account_name": "B", "bank_account_number": "123", "bank_name": "BCA",
		"investor_uuid": invB["uuid"]})

	trade := func(investor, agent any) resp {
		body := map[string]any{"bond_uuid": bond["uuid"], "investor_uuid": investor, "nominal": "1000000", "trade_date": "2026-01-15"}
		if agent != nil {
			body["marketing_agent_uuid"] = agent
		}
		return e.do("POST", "/api/v1/bond-trades", admin, body)
	}
	if got := errorFields(e.expect(trade(invB["uuid"], nil), 422, "investor of another client")); len(got) != 1 || got[0] != "investor_uuid:same_client" {
		t.Fatalf("investor check: %v", got)
	}
	if got := errorFields(e.expect(trade(invA["uuid"], agentB["uuid"]), 422, "agent of another client")); len(got) != 1 || got[0] != "marketing_agent_uuid:same_client" {
		t.Fatalf("agent check: %v", got)
	}
	e.expect(trade(invA["uuid"], nil), 201, "same client")
	e.expect(e.do("POST", "/api/v1/agent-fee-transactions", admin, map[string]any{"marketing_agent_uuid": agentB["uuid"],
		"bond_uuid": bond["uuid"], "outstanding_value": "1"}), 422, "fee for another client's agent")
	invAPath := "/investors/" + invA["uuid"].(string)
	e.expect(e.do("PUT", "/api/v1"+invAPath, admin, map[string]any{"investor_name": "Investor A", "client_uuid": cb},
		"If-Match", e.etag(admin, invAPath)), 409, "move investor to another client")

	userA := e.userWith(admin, "CLIENT-A", "client.a", "ClientA-Pass-123", ca, "investor:read", "bank_account:read",
		"marketing_agent:read", "investor_data_history:create")
	if inv := items(e.expect(e.do("GET", "/api/v1/investors", userA, nil), 200, "investors")); len(inv) != 1 || inv[0]["uuid"] != invA["uuid"] {
		t.Fatalf("client A sees investors %v", inv)
	}
	e.expect(e.do("GET", "/api/v1/investors/"+invB["uuid"].(string), userA, nil), 404, "other client's investor")
	if n := len(items(e.expect(e.do("GET", "/api/v1/bank-accounts", userA, nil), 200, "accounts"))); n != 0 {
		t.Fatalf("client A sees %d bank accounts of client B", n)
	}
	if n := len(items(e.expect(e.do("GET", "/api/v1/marketing-agents", userA, nil), 200, "agents"))); n != 0 {
		t.Fatalf("client A sees %d agents of client B", n)
	}
	e.expect(e.do("POST", "/api/v1/investors/"+invB["uuid"].(string)+"/change-requests", userA,
		map[string]any{"investor_name": "Ganti", "client_uuid": cb}), 404, "change request for other client's investor")
}

// A3 + A10: payout batches belong to one client; whoever edited a line is a
// maker and cannot approve the batch.
func TestPayoutBatchPerClientAndMakerChecker(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	ca := e.create(admin, "/clients", map[string]any{"client_name": "PT A", "client_code": "PA"})["uuid"].(string)
	cb := e.create(admin, "/clients", map[string]any{"client_name": "PT B", "client_code": "PB"})["uuid"].(string)
	retired := func(client, name string) map[string]any {
		return e.create(admin, "/members", map[string]any{"member_name": name, "client_uuid": client, "status": 2,
			"pension_benefit_value": "1000000", "retired_date": "2025-01-01"})
	}
	ma := retired(ca, "Pensiunan A")
	mb := retired(cb, "Pensiunan B")
	gen := func(token, client string) resp {
		return e.do("POST", "/api/v1/benefit-payout-batches/generate", token, map[string]any{"client_uuid": client, "year": 2026, "month": 11})
	}
	batchA := e.expect(gen(admin, ca), 201, "batch A").data()
	if batchA["total_beneficiaries"] != float64(1) || batchA["client_uuid"] != ca {
		t.Fatalf("batch A must hold client A's member only: %v", batchA)
	}
	batchB := e.expect(gen(admin, cb), 201, "batch B").data()
	if batchB["uuid"] == batchA["uuid"] {
		t.Fatal("each client gets its own batch")
	}
	bPath := "/benefit-payout-batches/" + batchA["uuid"].(string)
	e.expect(e.do("POST", "/api/v1/member-benefit-payouts", admin, map[string]any{"benefit_payout_batch_uuid": batchA["uuid"],
		"member_uuid": mb["uuid"], "benefit_payout_value": "1"}), 422, "member of another client")

	userB := e.userWith(admin, "CLIENT-B", "client.b", "ClientB-Pass-123", cb, "benefit_payout_batch:read",
		"benefit_payout_batch:approve", "benefit_payout_batch:generate")
	if bs := items(e.expect(e.do("GET", "/api/v1/benefit-payout-batches", userB, nil), 200, "batches")); len(bs) != 1 || bs[0]["uuid"] != batchB["uuid"] {
		t.Fatalf("client B sees batches %v", bs)
	}
	e.expect(e.do("GET", "/api/v1"+bPath, userB, nil), 404, "other client's batch")
	e.expect(e.do("POST", "/api/v1"+bPath+"/approve", userB, map[string]any{}, "If-Match", e.etag(admin, bPath)), 404, "approve other client's batch")
	e.expect(gen(userB, ca), 422, "generate for other client")

	editor := e.userWith(admin, "PAYOUT-EDIT", "payout.edit", "PayoutEdit-Pass-1", "", "benefit_payout_batch:read",
		"benefit_payout_batch:approve", "member_benefit_payout:read", "member_benefit_payout:update")
	line := items(e.expect(e.do("GET", "/api/v1"+bPath+"/member-benefit-payouts", admin, nil), 200, "lines"))[0]
	linePath := "/member-benefit-payouts/" + line["uuid"].(string)
	e.expect(e.do("PUT", "/api/v1"+linePath, editor, map[string]any{"benefit_payout_batch_uuid": batchA["uuid"], "member_uuid": ma["uuid"],
		"benefit_payout_value": "1000000", "benefit_payout_tax_value": "50000"}, "If-Match", e.etag(admin, linePath)), 200, "edit line")
	e.expect(e.do("POST", "/api/v1"+bPath+"/approve", editor, map[string]any{}, "If-Match", e.etag(admin, bPath)), 403, "editor approves")
	checker := e.userWith(admin, "PAYOUT-CHK", "payout.chk", "PayoutChk-Pass-1", "", "benefit_payout_batch:read", "benefit_payout_batch:approve")
	e.expect(e.do("POST", "/api/v1"+bPath+"/approve", checker, map[string]any{}, "If-Match", e.etag(admin, bPath)), 200, "independent checker")
}

// A5: users bound to a client read their client's activity log only.
func TestActivityLogClientScope(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	ca := e.create(admin, "/clients", map[string]any{"client_name": "PT A", "client_code": "PA"})["uuid"].(string)
	cb := e.create(admin, "/clients", map[string]any{"client_name": "PT B", "client_code": "PB"})["uuid"].(string)
	userA := e.userWith(admin, "LOG-A", "log.a", "LogA-Pass-12345", ca, "activity_log:read", "member:create", "member:read")
	userB := e.userWith(admin, "LOG-B", "log.b", "LogB-Pass-12345", cb, "activity_log:read", "member:create", "member:read")
	e.create(userA, "/members", map[string]any{"member_name": "Anggota A", "client_uuid": ca})
	e.create(userB, "/members", map[string]any{"member_name": "Anggota B", "client_uuid": cb})
	e.ship()

	logsA := items(e.expect(e.do("GET", "/api/v1/activity-logs?per_page=100", userA, nil), 200, "logs A"))
	sawCreate := false
	for _, l := range logsA {
		if l["client_uuid"] != ca {
			t.Fatalf("client A sees an event of another client: %v", l)
		}
		sawCreate = sawCreate || l["log_action"] == "member.create"
	}
	if !sawCreate {
		t.Fatalf("client A must see its own events: %v", logsA)
	}
	var otherID string
	if err := e.logPool.QueryRow(context.Background(), "SELECT uuid::text FROM activity_log WHERE client_uuid = $1 LIMIT 1", cb).Scan(&otherID); err != nil {
		t.Fatal(err)
	}
	e.expect(e.do("GET", "/api/v1/activity-logs/"+otherID, userA, nil), 404, "other client's event")
	e.expect(e.do("GET", "/api/v1/activity-logs/"+otherID, admin, nil), 200, "admin sees every client")
}

// A4: a file is readable through its owning record: read permission on the
// record plus the record within the actor's scope.
func TestFileAccessFollowsOwner(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	ca := e.create(admin, "/clients", map[string]any{"client_name": "PT A", "client_code": "PA"})["uuid"].(string)
	cb := e.create(admin, "/clients", map[string]any{"client_name": "PT B", "client_code": "PB"})["uuid"].(string)
	member := e.create(admin, "/members", map[string]any{"member_name": "Anggota A", "client_uuid": ca, "status": 1})
	pdf := []byte("%PDF-1.7\n1 0 obj << /Type /Catalog >> endobj\n%%EOF")
	doc := e.expect(e.upload("/api/v1/files/documents", admin, "member_document.document", "sk.pdf", pdf), 201, "upload").data()
	e.create(admin, "/member-documents", map[string]any{"member_uuid": member["uuid"], "document_file_uuid": doc["uuid"]})
	download := "/api/v1/files/" + doc["uuid"].(string) + "/download"

	sameClient := e.userWith(admin, "DOC-A", "doc.a", "DocA-Pass-12345", ca, "member_document:read")
	e.expect(e.do("GET", download, sameClient, nil), 302, "reader of the owning record")
	otherClient := e.userWith(admin, "DOC-B", "doc.b", "DocB-Pass-12345", cb, "member_document:read", "file_object:read")
	e.expect(e.do("GET", download, otherClient, nil), 404, "other client, even with file_object:read")
	global := e.userWith(admin, "DOC-G", "doc.g", "DocG-Pass-12345", "", "file_object:read")
	e.expect(e.do("GET", download, global, nil), 302, "global file_object:read")
}

// A7: an access token dies with its session (logout, password change).
func TestAccessTokenEndsWithSession(t *testing.T) {
	e := setup(t)
	access, refresh := e.login("admin", adminPassword)
	r := e.expect(e.do("POST", "/api/v1/auth/refresh", "", map[string]string{"refresh_token": refresh}), 200, "refresh")
	access2, refresh2 := r.data()["access_token"].(string), r.data()["refresh_token"].(string)
	e.expect(e.do("GET", "/api/v1/me", access, nil), 200, "rotation keeps the session")
	e.expect(e.do("POST", "/api/v1/auth/logout", "", map[string]string{"refresh_token": refresh2}), 204, "logout")
	e.expect(e.do("GET", "/api/v1/me", access, nil), 401, "old token after logout")
	e.expect(e.do("GET", "/api/v1/me", access2, nil), 401, "new token after logout")

	access3, _ := e.login("admin", adminPassword)
	e.expect(e.do("POST", "/api/v1/auth/change-password", access3, map[string]string{"old_password": adminPassword,
		"new_password": "Rahasia-Baru-456!"}), 204, "change password")
	e.expect(e.do("GET", "/api/v1/me", access3, nil), 401, "token after password change")
}

// A9: tax numbers of beneficiaries and issuers are PII.
func TestTaxNumbersAreMasked(t *testing.T) {
	e := setup(t)
	admin, _ := e.login("admin", adminPassword)
	client := e.create(admin, "/clients", map[string]any{"client_name": "PT A", "client_code": "PA"})["uuid"].(string)
	member := e.create(admin, "/members", map[string]any{"member_name": "Anggota", "client_uuid": client})
	tr := e.create(admin, "/tax-reports", map[string]any{"member_uuid": member["uuid"], "tax_report_number": "TR-1",
		"beneficiary_tax_number": "098765432109876"})
	em := e.create(admin, "/emitents", map[string]any{"emitent_name": "PT Contoh Tbk", "npwp": "012345678901234"})
	if tr["beneficiary_tax_number"] != "098765432109876" || em["npwp"] != "012345678901234" {
		t.Fatalf("holders of pii:read see the values: %v %v", tr, em)
	}
	reader := e.userWith(admin, "PII-NO", "pii.no", "PiiNo-Pass-12345", "", "tax_report:read", "emitent:read")
	if v := e.expect(e.do("GET", "/api/v1/tax-reports/"+tr["uuid"].(string), reader, nil), 200, "tax report").data()["beneficiary_tax_number"]; v == "098765432109876" {
		t.Fatal("beneficiary_tax_number must be masked without pii:read")
	}
	if v := e.expect(e.do("GET", "/api/v1/emitents/"+em["uuid"].(string), reader, nil), 200, "emitent").data()["npwp"]; v == "012345678901234" {
		t.Fatal("npwp must be masked without pii:read")
	}
}
