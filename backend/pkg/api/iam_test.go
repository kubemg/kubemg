package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kubemg/kubemg/backend/pkg/auth"
	"github.com/kubemg/kubemg/backend/pkg/db"
)

type userListResponse struct {
	Users []userResponse `json:"users"`
}

type groupListResponse struct {
	Groups []groupResponse `json:"groups"`
}

type permissionListResponse struct {
	UserPermissions  []permissionResponse `json:"user_permissions"`
	GroupPermissions []permissionResponse `json:"group_permissions"`
}

func validUserPayload() map[string]any {
	return map[string]any{
		"username":    "devops",
		"email":       "devops@example.com",
		"password":    "correct-horse",
		"system_role": db.SystemRoleUser,
	}
}

func TestListUsersRequiresAdmin(t *testing.T) {
	env := newTestEnv(t)
	user := env.store.addUser("devops", "pw", db.RoleUser)

	rec := env.do(t, http.MethodGet, "/api/v1/users", env.tokenFor(t, user), nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, rec.Code)
	}
}

func TestListUsersNeverLeaksPasswordHashes(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	env.store.addUser("devops", "pw", db.RoleUser)

	rec := env.do(t, http.MethodGet, "/api/v1/users", env.tokenFor(t, admin), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	body := decode[userListResponse](t, rec)
	if len(body.Users) != 2 {
		t.Fatalf("expected 2 users, got %d", len(body.Users))
	}
	if got := rec.Body.String(); strings.Contains(got, "password") || strings.Contains(got, "$2a$") {
		t.Fatalf("user list leaked credential material: %s", got)
	}
}

func TestCreateUser(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)

	rec := env.do(t, http.MethodPost, "/api/v1/users", env.tokenFor(t, admin), validUserPayload())
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusCreated, rec.Code, rec.Body.String())
	}

	body := decode[userResponse](t, rec)
	if body.ID == 0 {
		t.Fatal("expected a persisted user id")
	}
	if !body.IsActive {
		t.Fatal("a new user must start active")
	}
	if body.SystemRole != db.SystemRoleUser || body.Role != db.RoleUser {
		t.Fatalf("unexpected roles: system=%q legacy=%q", body.SystemRole, body.Role)
	}
}

func TestCreateUserRejectsShortPassword(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)

	payload := validUserPayload()
	payload["password"] = "short"

	rec := env.do(t, http.MethodPost, "/api/v1/users", env.tokenFor(t, admin), payload)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}
}

func TestCreateUserRejectsDuplicateUsername(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	env.store.addUser("devops", "pw", db.RoleUser)

	rec := env.do(t, http.MethodPost, "/api/v1/users", env.tokenFor(t, admin), validUserPayload())
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected status %d, got %d", http.StatusConflict, rec.Code)
	}
}

func TestCreateSuperAdminRequiresSuperAdmin(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)

	payload := validUserPayload()
	payload["system_role"] = db.SystemRoleSuperAdmin

	rec := env.do(t, http.MethodPost, "/api/v1/users", env.tokenFor(t, admin), payload)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestOnlyASuperAdminMayGrantRecordingAccess(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	root := env.store.addSuperAdmin("root", "pw")
	target := env.store.addUser("security", "pw", db.RoleAdmin)

	// An admin granting it to anyone — themselves included — would make the
	// capability decorative, so this is refused rather than ignored: an
	// administrator who believed it had been granted would believe the wrong
	// thing about who can watch recordings.
	rec := env.do(t, http.MethodPut, "/api/v1/users/"+itoa(target.ID), env.tokenFor(t, admin),
		map[string]any{"can_view_recordings": true})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
	if target.CanViewRecordings {
		t.Fatal("the capability must not have been granted")
	}

	rec = env.do(t, http.MethodPut, "/api/v1/users/"+itoa(target.ID), env.tokenFor(t, root),
		map[string]any{"can_view_recordings": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}
	if body := decode[userResponse](t, rec); !body.CanViewRecordings {
		t.Fatal("a super admin's grant must take effect")
	}

	// Creating an account with it is the same authorization.
	payload := validUserPayload()
	payload["username"] = "watcher"
	payload["can_view_recordings"] = true
	rec = env.do(t, http.MethodPost, "/api/v1/users", env.tokenFor(t, admin), payload)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d creating a viewer, got %d (%s)",
			http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestSuperAdminReportsTheRecordingCapabilityImplicitly(t *testing.T) {
	env := newTestEnv(t)
	root := env.store.addSuperAdmin("root", "pw")

	// Nothing sets the column on this account. The console draws its
	// affordances from what the server resolves, so what it is told has to match
	// what the server will actually allow.
	rec := env.do(t, http.MethodGet, "/api/v1/auth/me", env.tokenFor(t, root), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}
	if body := decode[userResponse](t, rec); !body.CanViewRecordings {
		t.Fatal("a super admin holds the recording capability implicitly")
	}
}

func TestUpdateUserChangesSystemRole(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	target := env.store.addUser("devops", "pw", db.RoleUser)

	rec := env.do(t, http.MethodPut, "/api/v1/users/"+itoa(target.ID), env.tokenFor(t, admin),
		map[string]any{"system_role": db.SystemRoleAdmin, "email": "ops@example.com"})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	body := decode[userResponse](t, rec)
	if body.SystemRole != db.SystemRoleAdmin {
		t.Fatalf("expected system role %q, got %q", db.SystemRoleAdmin, body.SystemRole)
	}
	// The coarse role the JWT carries must follow the system role.
	if body.Role != db.RoleAdmin {
		t.Fatalf("expected legacy role %q, got %q", db.RoleAdmin, body.Role)
	}
	if body.Email != "ops@example.com" {
		t.Fatalf("expected the email to be updated, got %q", body.Email)
	}
}

func TestUpdateUserCannotChangeOwnSystemRole(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	env.store.addUser("other-admin", "pw", db.RoleAdmin)

	rec := env.do(t, http.MethodPut, "/api/v1/users/"+itoa(admin.ID), env.tokenFor(t, admin),
		map[string]any{"system_role": db.SystemRoleUser})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

// An administrator's own password changes only on their own route, with the
// current password: a stolen admin session must not set a new one here and
// lock the owner out. Somebody else's is still set here.
func TestUpdateUserRefusesYourOwnPassword(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	other := env.store.addUser("devops", "pw", db.RoleUser)

	rec := env.do(t, http.MethodPut, "/api/v1/users/"+itoa(admin.ID), env.tokenFor(t, admin),
		map[string]any{"password": "a-new-password"})
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "current password") {
		t.Fatalf("own password: want 403 naming the current password, got %d (%s)", rec.Code, rec.Body.String())
	}
	stored, err := env.store.UserByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	if !auth.CheckPassword(stored.PasswordHash, "pw") {
		t.Fatal("the refused request changed the password anyway")
	}

	rec = env.do(t, http.MethodPut, "/api/v1/users/"+itoa(other.ID), env.tokenFor(t, admin),
		map[string]any{"password": "a-new-password"})
	if rec.Code != http.StatusOK {
		t.Fatalf("somebody else's password: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}

	// The seeded administrator still holds its original password, but setup is
	// complete: the exception the wizard uses is closed.
	env.store.settings[db.SettingBootstrapAdminID] = itoa(admin.ID)
	env.store.settings[db.SettingSetupCompletedAt] = "2026-01-01T00:00:00Z"
	rec = env.do(t, http.MethodPut, "/api/v1/users/"+itoa(admin.ID), env.tokenFor(t, admin),
		map[string]any{"password": "a-new-password"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("seeded password after setup: want 403, got %d (%s)", rec.Code, rec.Body.String())
	}
}

// An admin can strip every other admin, but never itself, so an active admin
// always survives whatever an administrative session does.
func TestAdminCannotRemoveItself(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	other := env.store.addUser("other-admin", "pw", db.RoleAdmin)
	token := env.tokenFor(t, admin)

	rec := env.do(t, http.MethodDelete, "/api/v1/users/"+itoa(other.ID), token, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusNoContent, rec.Code, rec.Body.String())
	}

	rec = env.do(t, http.MethodDelete, "/api/v1/users/"+itoa(admin.ID), token, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected self-delete to be refused, got %d (%s)", rec.Code, rec.Body.String())
	}
	if _, ok := env.store.users[admin.ID]; !ok {
		t.Fatal("the caller's own account must survive")
	}
}

func TestSuperAdminIsProtectedFromPlainAdmins(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	root := env.store.addUser("root", "pw", db.RoleAdmin)
	root.SystemRole = db.SystemRoleSuperAdmin

	rec := env.do(t, http.MethodDelete, "/api/v1/users/"+itoa(root.ID), env.tokenFor(t, admin), nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}

	rec = env.do(t, http.MethodPut, "/api/v1/users/"+itoa(root.ID), env.tokenFor(t, admin),
		map[string]any{"system_role": db.SystemRoleUser})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestSetUserStatusDisablesAccount(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	target := env.store.addUser("devops", "pw", db.RoleUser)

	rec := env.do(t, http.MethodPatch, "/api/v1/users/"+itoa(target.ID)+"/status",
		env.tokenFor(t, admin), map[string]any{"is_active": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}
	if decode[userResponse](t, rec).IsActive {
		t.Fatal("expected the account to be disabled")
	}

	// A disabled account must lose access immediately, not at token expiry.
	rec = env.do(t, http.MethodGet, "/api/v1/clusters", env.tokenFor(t, target), nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected a disabled user to be refused, got %d", rec.Code)
	}
}

func TestSetUserStatusCannotDisableSelf(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	env.store.addUser("other-admin", "pw", db.RoleAdmin)

	rec := env.do(t, http.MethodPatch, "/api/v1/users/"+itoa(admin.ID)+"/status",
		env.tokenFor(t, admin), map[string]any{"is_active": false})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestLoginRefusesDisabledAccount(t *testing.T) {
	env := newTestEnv(t)
	user := env.store.addUser("devops", "correct-horse", db.RoleUser)
	user.IsActive = false

	rec := env.do(t, http.MethodPost, "/api/v1/auth/login", "",
		map[string]string{"username": "devops", "password": "correct-horse"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusForbidden, rec.Code, rec.Body.String())
	}
}

func TestLoginRecordsLastLogin(t *testing.T) {
	env := newTestEnv(t)
	user := env.store.addUser("devops", "correct-horse", db.RoleUser)

	rec := env.do(t, http.MethodPost, "/api/v1/auth/login", "",
		map[string]string{"username": "devops", "password": "correct-horse"})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}
	if env.store.users[user.ID].LastLoginAt == nil {
		t.Fatal("expected the sign-in to be stamped on the account")
	}
}

func TestDeleteUserDropsGrantsAndMemberships(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	target := env.store.addUser("devops", "pw", db.RoleUser)
	cluster := env.store.addCluster("dev-eu", db.EnvDev)
	group := env.store.addGroup("platform")
	env.store.grant(target.ID, cluster.ID, db.K8sRoleEdit, nil)
	_ = env.store.AddGroupMember(context.Background(), group.ID, target.ID)

	rec := env.do(t, http.MethodDelete, "/api/v1/users/"+itoa(target.ID), env.tokenFor(t, admin), nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusNoContent, rec.Code, rec.Body.String())
	}
	if _, ok := env.store.access[target.ID]; ok {
		t.Fatal("expected the user's cluster grants to be removed")
	}
	if env.store.members[group.ID][target.ID] {
		t.Fatal("expected the user's group membership to be removed")
	}
}

func TestCreateGroupAndManageMembers(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	member := env.store.addUser("devops", "pw", db.RoleUser)
	token := env.tokenFor(t, admin)

	rec := env.do(t, http.MethodPost, "/api/v1/groups", token,
		map[string]string{"name": "platform", "description": "Platform engineering"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusCreated, rec.Code, rec.Body.String())
	}
	group := decode[groupResponse](t, rec)

	rec = env.do(t, http.MethodPost, "/api/v1/groups/"+itoa(group.ID)+"/members", token,
		map[string]any{"user_id": member.ID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusCreated, rec.Code, rec.Body.String())
	}

	rec = env.do(t, http.MethodGet, "/api/v1/groups", token, nil)
	groups := decode[groupListResponse](t, rec).Groups
	if len(groups) != 1 || len(groups[0].MemberIDs) != 1 || groups[0].MemberIDs[0] != member.ID {
		t.Fatalf("unexpected group listing: %+v", groups)
	}

	rec = env.do(t, http.MethodDelete,
		"/api/v1/groups/"+itoa(group.ID)+"/members/"+itoa(member.ID), token, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusNoContent, rec.Code, rec.Body.String())
	}
}

func TestCreateGroupRejectsDuplicateName(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	env.store.addGroup("platform")

	rec := env.do(t, http.MethodPost, "/api/v1/groups", env.tokenFor(t, admin),
		map[string]string{"name": "platform"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected status %d, got %d", http.StatusConflict, rec.Code)
	}
}

func TestGroupRoutesRequireAdmin(t *testing.T) {
	env := newTestEnv(t)
	user := env.store.addUser("devops", "pw", db.RoleUser)

	rec := env.do(t, http.MethodGet, "/api/v1/groups", env.tokenFor(t, user), nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, rec.Code)
	}
}

func TestAssignAndRevokeUserPermission(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	target := env.store.addUser("devops", "pw", db.RoleUser)
	cluster := env.store.addCluster("dev-eu", db.EnvDev)
	token := env.tokenFor(t, admin)

	rec := env.do(t, http.MethodPost, "/api/v1/permissions/assign", token, map[string]any{
		"subject_type": "user",
		"subject_id":   target.ID,
		"cluster_id":   cluster.ID,
		"k8s_role":     db.K8sRoleEdit,
		"namespaces":   []string{"team-a", "team-b"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	body := decode[permissionResponse](t, rec)
	if body.SubjectName != "devops" || body.ClusterName != "dev-eu" {
		t.Fatalf("expected resolved display names, got %+v", body)
	}
	if len(body.Namespaces) != 2 {
		t.Fatalf("expected 2 namespaces, got %v", body.Namespaces)
	}

	// The grant must actually reach the user's cluster list.
	rec = env.do(t, http.MethodGet, "/api/v1/clusters", env.tokenFor(t, target), nil)
	clusters := decode[clusterListResponse](t, rec).Clusters
	if len(clusters) != 1 || clusters[0].K8sRole != db.K8sRoleEdit {
		t.Fatalf("expected the grant to be effective, got %+v", clusters)
	}

	rec = env.do(t, http.MethodPost, "/api/v1/permissions/revoke", token, map[string]any{
		"subject_type": "user",
		"subject_id":   target.ID,
		"cluster_id":   cluster.ID,
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusNoContent, rec.Code, rec.Body.String())
	}

	rec = env.do(t, http.MethodGet, "/api/v1/clusters", env.tokenFor(t, target), nil)
	if len(decode[clusterListResponse](t, rec).Clusters) != 0 {
		t.Fatal("expected the revoked cluster to disappear from the user's list")
	}
}

func TestGroupPermissionIsInheritedByMembers(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	member := env.store.addUser("devops", "pw", db.RoleUser)
	cluster := env.store.addCluster("dev-eu", db.EnvDev)
	group := env.store.addGroup("platform")
	token := env.tokenFor(t, admin)

	if err := env.store.AddGroupMember(context.Background(), group.ID, member.ID); err != nil {
		t.Fatalf("add group member: %v", err)
	}

	rec := env.do(t, http.MethodPost, "/api/v1/permissions/assign", token, map[string]any{
		"subject_type": "group",
		"subject_id":   group.ID,
		"cluster_id":   cluster.ID,
		"k8s_role":     db.K8sRoleView,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	rec = env.do(t, http.MethodGet, "/api/v1/clusters", env.tokenFor(t, member), nil)
	clusters := decode[clusterListResponse](t, rec).Clusters
	if len(clusters) != 1 || clusters[0].K8sRole != db.K8sRoleView {
		t.Fatalf("expected the member to inherit the group grant, got %+v", clusters)
	}
}

func TestDirectGrantWinsOverWeakerGroupGrant(t *testing.T) {
	env := newTestEnv(t)
	member := env.store.addUser("devops", "pw", db.RoleUser)
	cluster := env.store.addCluster("dev-eu", db.EnvDev)
	group := env.store.addGroup("platform")

	env.store.grant(member.ID, cluster.ID, db.K8sRoleEdit, []string{"team-a"})
	if err := env.store.AddGroupMember(context.Background(), group.ID, member.ID); err != nil {
		t.Fatalf("add group member: %v", err)
	}
	grant := db.GroupClusterAccess{GroupID: group.ID, ClusterID: cluster.ID, K8sRole: db.K8sRoleView}
	if err := env.store.AssignGroupAccess(context.Background(), &grant); err != nil {
		t.Fatalf("assign group access: %v", err)
	}

	rec := env.do(t, http.MethodGet, "/api/v1/clusters", env.tokenFor(t, member), nil)
	clusters := decode[clusterListResponse](t, rec).Clusters
	if len(clusters) != 1 || clusters[0].K8sRole != db.K8sRoleEdit {
		t.Fatalf("expected the stronger direct grant to win, got %+v", clusters)
	}
	// The group grant is unscoped, which means every namespace, so the merged
	// grant must not stay pinned to team-a.
	if len(clusters[0].Namespaces) != 0 {
		t.Fatalf("expected the unscoped grant to widen the scope, got %v", clusters[0].Namespaces)
	}
}

func TestAssignPermissionRejectsUnknownRole(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	target := env.store.addUser("devops", "pw", db.RoleUser)
	cluster := env.store.addCluster("dev-eu", db.EnvDev)

	rec := env.do(t, http.MethodPost, "/api/v1/permissions/assign", env.tokenFor(t, admin), map[string]any{
		"subject_type": "user",
		"subject_id":   target.ID,
		"cluster_id":   cluster.ID,
		"k8s_role":     "root",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}
}

func TestAssignPermissionRejectsUnknownCluster(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	target := env.store.addUser("devops", "pw", db.RoleUser)

	rec := env.do(t, http.MethodPost, "/api/v1/permissions/assign", env.tokenFor(t, admin), map[string]any{
		"subject_type": "user",
		"subject_id":   target.ID,
		"cluster_id":   4242,
		"k8s_role":     db.K8sRoleView,
	})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d", http.StatusNotFound, rec.Code)
	}
}

func TestListPermissionsSplitsUsersAndGroups(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	target := env.store.addUser("devops", "pw", db.RoleUser)
	cluster := env.store.addCluster("dev-eu", db.EnvDev)
	group := env.store.addGroup("platform")

	env.store.grant(target.ID, cluster.ID, db.K8sRoleEdit, []string{"team-a"})
	grant := db.GroupClusterAccess{GroupID: group.ID, ClusterID: cluster.ID, K8sRole: db.K8sRoleView}
	if err := env.store.AssignGroupAccess(context.Background(), &grant); err != nil {
		t.Fatalf("assign group access: %v", err)
	}

	rec := env.do(t, http.MethodGet, "/api/v1/permissions", env.tokenFor(t, admin), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d (%s)", http.StatusOK, rec.Code, rec.Body.String())
	}

	body := decode[permissionListResponse](t, rec)
	if len(body.UserPermissions) != 1 || body.UserPermissions[0].SubjectName != "devops" {
		t.Fatalf("unexpected user permissions: %+v", body.UserPermissions)
	}
	if len(body.GroupPermissions) != 1 || body.GroupPermissions[0].SubjectName != "platform" {
		t.Fatalf("unexpected group permissions: %+v", body.GroupPermissions)
	}
}

func TestPermissionRoutesRequireAdmin(t *testing.T) {
	env := newTestEnv(t)
	user := env.store.addUser("devops", "pw", db.RoleUser)

	rec := env.do(t, http.MethodGet, "/api/v1/permissions", env.tokenFor(t, user), nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected status %d, got %d", http.StatusForbidden, rec.Code)
	}
}

// A username becomes the impersonated identity's suffix on every cluster, so a
// name Kubernetes reads as one of its own identities is refused at the door —
// on create and on rename, with the rule stated rather than a bare 400.
func TestUsernamesKubernetesReadsAsItsOwnAreRefused(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	target := env.store.addUser("ada", "pw", db.RoleUser)

	for _, name := range []string{
		"system:serviceaccount:kube-system:backup-operator",
		"system:masters",
		"kubemg:shell-runner",
		"ada\nsystem:masters",
	} {
		payload := validUserPayload()
		payload["username"] = name
		rec := env.do(t, http.MethodPost, "/api/v1/users", env.tokenFor(t, admin), payload)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("create %q: expected status %d, got %d (%s)", name, http.StatusBadRequest, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "':'") {
			t.Fatalf("create %q: the refusal should state the rule, got %s", name, rec.Body.String())
		}

		rec = env.do(t, http.MethodPut, "/api/v1/users/"+itoa(target.ID), env.tokenFor(t, admin),
			map[string]any{"username": name})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("rename to %q: expected status %d, got %d (%s)", name, http.StatusBadRequest, rec.Code, rec.Body.String())
		}
	}
	if got := env.store.users[target.ID].Username; got != "ada" {
		t.Fatalf("a refused rename must not land, username is now %q", got)
	}

	// An email-shaped name is the common federated case and stays allowed.
	payload := validUserPayload()
	payload["username"] = "ada.lovelace@example.com"
	rec := env.do(t, http.MethodPost, "/api/v1/users", env.tokenFor(t, admin), payload)
	if rec.Code != http.StatusCreated {
		t.Fatalf("an email-shaped username should be accepted, got %d (%s)", rec.Code, rec.Body.String())
	}
}

// An admin token outlives the role it was minted with. A demoted or disabled
// administrator who kept one must not reach an admin route with it — the route
// reads the account, not the claim.
func TestAdminRoutesReadTheRoleFromTheAccountNotTheToken(t *testing.T) {
	env := newTestEnv(t)
	demoted := env.store.addUser("former-admin", "pw", db.RoleAdmin)
	disabled := env.store.addUser("disabled-admin", "pw", db.RoleAdmin)
	staleDemoted := env.tokenFor(t, demoted)
	staleDisabled := env.tokenFor(t, disabled)

	demoted.SystemRole = db.SystemRoleUser
	demoted.Normalize()
	disabled.IsActive = false

	payload := validUserPayload()
	payload["username"] = "backdoor"
	payload["system_role"] = db.SystemRoleAdmin
	for name, token := range map[string]string{"demoted": staleDemoted, "disabled": staleDisabled} {
		for _, call := range []struct{ method, path string }{
			{http.MethodPost, "/api/v1/users"},
			{http.MethodGet, "/api/v1/users"},
			{http.MethodGet, "/api/v1/settings"},
		} {
			rec := env.do(t, call.method, call.path, token, payload)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s %s: want 403, got %d (%s)", name, call.method, call.path, rec.Code, rec.Body.String())
			}
		}
	}
	if _, err := env.store.UserByUsername(context.Background(), "backdoor"); err == nil {
		t.Fatal("a demoted administrator created an account")
	}

	// A current administrator still gets through.
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	if rec := env.do(t, http.MethodGet, "/api/v1/users", env.tokenFor(t, admin), nil); rec.Code != http.StatusOK {
		t.Fatalf("a current admin: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
}

// A grant's namespaces are pasted into the PromQL and LogsQL KubeMG writes for
// a scoped caller, so only real namespace names are stored.
func TestAssignPermissionRefusesANamespaceThatIsNotOne(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	target := env.store.addUser("devops", "pw", db.RoleUser)
	cluster := env.store.addCluster("dev-eu", db.EnvDev)

	for _, namespace := range []string{"[a-z0-9-]+", `a"b`, "team a", "UPPER", strings.Repeat("a", 64)} {
		rec := env.do(t, http.MethodPost, "/api/v1/permissions/assign", env.tokenFor(t, admin), map[string]any{
			"subject_type": "user",
			"subject_id":   target.ID,
			"cluster_id":   cluster.ID,
			"k8s_role":     db.K8sRoleView,
			"namespaces":   []string{"team-a", namespace},
		})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%q: want 400, got %d (%s)", namespace, rec.Code, rec.Body.String())
		}
	}
}

// A Slack member ID is linked by an administrator, checked for shape, and held
// by one account at most; "" unlinks it.
func TestLinkingASlackMemberToAnAccount(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	ada := env.store.addUser("ada", "pw", db.RoleAdmin)
	bob := env.store.addUser("bob", "pw", db.RoleUser)
	token := env.tokenFor(t, admin)
	put := func(user *db.User, id string) *httptest.ResponseRecorder {
		return env.do(t, http.MethodPut, "/api/v1/users/"+itoa(user.ID), token, map[string]any{"slack_user_id": id})
	}

	if rec := put(ada, "@ada"); rec.Code != http.StatusBadRequest {
		t.Fatalf("a handle instead of a member ID: want 400, got %d", rec.Code)
	}
	if rec := put(ada, "u0ada1"); rec.Code != http.StatusOK || ada.SlackUserID != "U0ADA1" {
		t.Fatalf("link: %d %q", rec.Code, ada.SlackUserID)
	}
	if rec := put(bob, "U0ADA1"); rec.Code != http.StatusConflict {
		t.Fatalf("the same member on a second account: want 409, got %d", rec.Code)
	}
	if rec := put(ada, ""); rec.Code != http.StatusOK || ada.SlackUserID != "" {
		t.Fatalf("unlink: %d %q", rec.Code, ada.SlackUserID)
	}
	if rec := env.do(t, http.MethodPut, "/api/v1/users/"+itoa(admin.ID), env.tokenFor(t, bob),
		map[string]any{"slack_user_id": "U0BOB"}); rec.Code != http.StatusForbidden {
		t.Fatalf("a non-admin linking: want 403, got %d", rec.Code)
	}
}

// The custom role asserts only a group's team name, so it is granted to a group
// on an agent cluster, and refused with a reason everywhere else.
func TestCustomRoleIsAGroupGrantOnAnAgentCluster(t *testing.T) {
	env := newTestEnv(t)
	admin := env.store.addUser("admin", "pw", db.RoleAdmin)
	member := env.store.addUser("devops", "pw", db.RoleUser)
	group := env.store.addGroup("Payments Team")
	agent := env.store.addAgentCluster("edge", db.EnvDev, "kmg_tok")
	direct := env.store.addCluster("prod-eu", db.EnvProd)
	token := env.tokenFor(t, admin)
	assign := func(body map[string]any) *httptest.ResponseRecorder {
		return env.do(t, http.MethodPost, "/api/v1/permissions/assign", token, body)
	}

	// A user, directly: there is no team name to bind.
	rec := assign(map[string]any{"subject_type": "user", "subject_id": member.ID, "cluster_id": agent.ID, "k8s_role": "custom"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "for a group") {
		t.Fatalf("a direct custom grant: expected 400 with a reason, got %d (%s)", rec.Code, rec.Body.String())
	}
	// A group, on a direct-mode cluster: no agent, no team group.
	rec = assign(map[string]any{"subject_type": "group", "subject_id": group.ID, "cluster_id": direct.ID, "k8s_role": "custom"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "agent cluster") {
		t.Fatalf("custom on a direct cluster: expected 409 with a reason, got %d (%s)", rec.Code, rec.Body.String())
	}
	// A group with no Kubernetes name yet.
	nameless := env.store.addGroup("Legacy")
	nameless.K8sName = ""
	rec = assign(map[string]any{"subject_type": "group", "subject_id": nameless.ID, "cluster_id": agent.ID, "k8s_role": "custom"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Kubernetes name") {
		t.Fatalf("custom for a group without a name: expected 409, got %d (%s)", rec.Code, rec.Body.String())
	}
	// The case that works.
	rec = assign(map[string]any{"subject_type": "group", "subject_id": group.ID, "cluster_id": agent.ID, "k8s_role": "custom"})
	if rec.Code != http.StatusOK {
		t.Fatalf("custom for a group on an agent cluster: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	if got := env.store.groupAccess[group.ID][agent.ID].K8sRole; got != db.K8sRoleCustom {
		t.Fatalf("stored role = %q, want custom", got)
	}
	// An unknown role is still refused.
	rec = assign(map[string]any{"subject_type": "group", "subject_id": group.ID, "cluster_id": agent.ID, "k8s_role": "root"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown role: expected 400, got %d", rec.Code)
	}
}

// An SSO rule's Kubernetes role is a direct grant to whoever it matches, with no
// group behind it, so custom is refused there with the way to do it instead.
func TestSSORuleCannotGrantCustomDirectly(t *testing.T) {
	s := &server{}
	err := s.applyMappingRequest(context.Background(),
		ssoMappingRequest{ExternalGroupPattern: "platform", TargetK8sRole: db.K8sRoleCustom},
		&db.SSOGroupMapping{}, false)
	if err == nil || !strings.Contains(err.Error(), "for a group") {
		t.Fatalf("expected a refusal naming the group route, got %v", err)
	}
}
