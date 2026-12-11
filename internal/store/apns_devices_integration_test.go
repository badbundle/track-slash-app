package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bradleymackey/track-slash/internal/model"
	"github.com/bradleymackey/track-slash/internal/store"
	"github.com/google/uuid"
)

// mustDeviceSignIn creates a token of kind for the user, as the one an iOS
// device registers with.
func mustDeviceSignIn(t *testing.T, env *sprintsTestEnv, userID uuid.UUID, kind model.AuthTokenKind) model.AuthToken {
	t.Helper()
	created, err := env.store.CreateAuthToken(env.ctx, store.CreateAuthTokenParams{UserID: userID, Kind: kind, Name: "device sign-in"})
	if err != nil {
		t.Fatalf("CreateAuthToken: %v", err)
	}
	return created.Token
}

func pushDeviceSignIn(t *testing.T, env *sprintsTestEnv, endpoint string) uuid.NullUUID {
	t.Helper()
	var id uuid.NullUUID
	if err := env.pool.QueryRow(env.ctx, `SELECT auth_token_id FROM push_subscriptions WHERE endpoint = $1`, endpoint).Scan(&id); err != nil {
		t.Fatalf("read device sign-in: %v", err)
	}
	return id
}

func TestAPNsDeviceRegistration(t *testing.T) {
	t.Parallel()
	env := newSprintsEnv(t)
	suffix := strings.ToLower(uniqueProjectKey(t))
	first, err := env.store.CreateUserProfile(env.ctx, "apnsone"+suffix, "apns-one@example.com", "Apns One")
	if err != nil {
		t.Fatal(err)
	}
	second, err := env.store.CreateUserProfile(env.ctx, "apnstwo"+suffix, "apns-two@example.com", "Apns Two")
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("ab", 32)
	firstSignIn := mustDeviceSignIn(t, env, first.ID, model.AuthTokenKindSession)
	secondSignIn := mustDeviceSignIn(t, env, second.ID, model.AuthTokenKindSession)

	device, err := env.store.UpsertAPNsDevice(env.ctx, first.ID, firstSignIn.ID, " "+strings.ToUpper(token)+" ", "Bradley's iPhone")
	if err != nil || device.Endpoint != token || device.UserID != first.ID || device.DisabledAt != nil {
		t.Fatalf("register = %+v, %v", device, err)
	}
	if got := pushDeviceSignIn(t, env, token); got.UUID != firstSignIn.ID {
		t.Fatalf("device sign-in = %v, want the token that registered it", got)
	}
	if active, err := env.store.PushSubscriptionActive(env.ctx, first.ID, token); err != nil || !active {
		t.Fatalf("active = %v, %v", active, err)
	}

	// The token follows the person who registered it last.
	moved, err := env.store.UpsertAPNsDevice(env.ctx, second.ID, secondSignIn.ID, token, "")
	if err != nil || moved.ID != device.ID || moved.UserID != second.ID {
		t.Fatalf("moved = %+v, %v", moved, err)
	}
	if got := pushDeviceSignIn(t, env, token); got.UUID != secondSignIn.ID {
		t.Fatalf("moved device sign-in = %v, want the second user's token", got)
	}
	if active, _ := env.store.PushSubscriptionActive(env.ctx, first.ID, token); active {
		t.Fatal("first user still holds the token")
	}

	// Disabling then registering again revives the row.
	if err := env.store.DisablePushSubscription(env.ctx, second.ID, token); err != nil {
		t.Fatal(err)
	}
	if revived, err := env.store.UpsertAPNsDevice(env.ctx, second.ID, secondSignIn.ID, token, ""); err != nil || revived.DisabledAt != nil {
		t.Fatalf("revived = %+v, %v", revived, err)
	}

	for name, args := range map[string]string{"short": "abc", "not hex": strings.Repeat("zz", 32), "empty": ""} {
		if _, err := env.store.UpsertAPNsDevice(env.ctx, first.ID, firstSignIn.ID, args, ""); !errors.Is(err, store.ErrConflict) {
			t.Errorf("%s token err = %v", name, err)
		}
	}
	if _, err := env.store.UpsertAPNsDevice(env.ctx, first.ID, firstSignIn.ID, token, strings.Repeat("n", 501)); !errors.Is(err, store.ErrConflict) {
		t.Errorf("long name err = %v", err)
	}
	if _, err := env.store.UpsertAPNsDevice(env.ctx, uuid.New(), firstSignIn.ID, strings.Repeat("cd", 32), ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown user err = %v", err)
	}
	// A device is bound to a token of the person it belongs to, and to no
	// other: neither someone else's token nor an unknown one registers it,
	// and the device stays with whoever held it.
	for name, signIn := range map[string]uuid.UUID{"another user's": firstSignIn.ID, "unknown": uuid.New()} {
		if _, err := env.store.UpsertAPNsDevice(env.ctx, second.ID, signIn, token, ""); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s sign-in err = %v", name, err)
		}
	}
	if got := pushDeviceSignIn(t, env, token); got.UUID != secondSignIn.ID {
		t.Fatalf("device sign-in after refused registrations = %v", got)
	}

	// Nor does a token that no longer works, or a connector's: a request that
	// was already under way when its token was revoked must not bring a
	// device back, and no revocation of a connector reaches a device.
	for name, spoil := range map[string]string{
		"revoked":   `UPDATE auth_tokens SET revoked_at = now() WHERE id = $1`,
		"expired":   `UPDATE auth_tokens SET expires_at = now() - INTERVAL '1 hour' WHERE id = $1`,
		"connector": `UPDATE auth_tokens SET kind = 'oauth' WHERE id = $1`,
	} {
		signIn := mustDeviceSignIn(t, env, first.ID, model.AuthTokenKindSession)
		if _, err := env.pool.Exec(env.ctx, spoil, signIn.ID); err != nil {
			t.Fatalf("%s token: %v", name, err)
		}
		if _, err := env.store.UpsertAPNsDevice(env.ctx, first.ID, signIn.ID, strings.Repeat("ee", 32), ""); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s sign-in err = %v", name, err)
		}
	}
	if n := 0; env.pool.QueryRow(env.ctx, `SELECT count(*) FROM push_subscriptions WHERE endpoint = $1`, strings.Repeat("ee", 32)).Scan(&n) != nil || n != 0 {
		t.Fatalf("devices registered with a token that does not work = %d", n)
	}
}

// Revoking the token an iOS device registered with ends that device's pushes
// and drops what was queued for it. A device registered with another token is
// left alone, and an expired token alone does not end its device's pushes.
func TestRevokingATokenDisablesTheDevicesItRegistered(t *testing.T) {
	t.Parallel()
	env := newSprintsEnv(t)
	project, err := env.store.GetProject(env.ctx, env.projectID)
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	member := mustPushProjectMember(t, env, "devicerevoke")
	lost := mustDeviceSignIn(t, env, member.ID, model.AuthTokenKindSession)
	kept := mustDeviceSignIn(t, env, member.ID, model.AuthTokenKindSession)
	lapsed := mustDeviceSignIn(t, env, member.ID, model.AuthTokenKindSession)
	lostPhone, keptPhone, lapsedPhone := strings.Repeat("a1", 32), strings.Repeat("b2", 32), strings.Repeat("c3", 32)
	for endpoint, signIn := range map[string]model.AuthToken{lostPhone: lost, keptPhone: kept, lapsedPhone: lapsed} {
		if _, err := env.store.UpsertAPNsDevice(env.ctx, member.ID, signIn.ID, endpoint, "iPhone"); err != nil {
			t.Fatalf("UpsertAPNsDevice: %v", err)
		}
	}
	if _, err := env.pool.Exec(env.ctx, `UPDATE auth_tokens SET expires_at = $2 WHERE id = $1`, lapsed.ID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("expire token: %v", err)
	}
	if _, err := env.store.CreateIssue(store.WithActor(env.ctx, project.OwnerID), store.CreateIssueParams{
		ProjectID: env.projectID, Title: "push before revocation", AssigneeID: &member.ID,
	}); err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	if created := mustMaterializePushEvents(t, env); created != 3 {
		t.Fatalf("queued deliveries = %d, want 3", created)
	}

	if err := env.store.RevokeAuthTokenForUser(env.ctx, member.ID, lost.ID); err != nil {
		t.Fatalf("RevokeAuthTokenForUser: %v", err)
	}
	for endpoint, want := range map[string]bool{lostPhone: false, keptPhone: true, lapsedPhone: true} {
		if active, err := env.store.PushSubscriptionActive(env.ctx, member.ID, endpoint); err != nil || active != want {
			t.Fatalf("device %s active = %v, %v, want %v", endpoint[:2], active, err, want)
		}
	}
	pending := map[string]int{}
	rows, err := env.pool.Query(env.ctx, `
		SELECT s.endpoint, count(*) FROM push_notification_deliveries d
		JOIN push_subscriptions s ON s.id = d.subscription_id
		WHERE d.user_id = $1 AND d.delivered_at IS NULL AND d.suppressed_at IS NULL AND d.failed_at IS NULL
		GROUP BY s.endpoint
	`, member.ID)
	if err != nil {
		t.Fatalf("pending deliveries: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var endpoint string
		var count int
		if err := rows.Scan(&endpoint, &count); err != nil {
			t.Fatalf("scan pending: %v", err)
		}
		pending[endpoint] = count
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("pending deliveries: %v", err)
	}
	if len(pending) != 2 || pending[keptPhone] != 1 || pending[lapsedPhone] != 1 {
		t.Fatalf("pending deliveries = %v, want one each for the devices still signed in", pending)
	}

	// Registering again, with a token that works, brings the device back.
	if revived, err := env.store.UpsertAPNsDevice(env.ctx, member.ID, kept.ID, lostPhone, "iPhone"); err != nil || revived.DisabledAt != nil {
		t.Fatalf("revived = %+v, %v", revived, err)
	}
}

// waitForDeviceLockWaits waits until n statements in this test's database are
// blocked on a lock.
func waitForDeviceLockWaits(t *testing.T, env *sprintsTestEnv, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := env.pool.QueryRow(env.ctx, `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'
		`).Scan(&waiting); err != nil {
			t.Fatalf("count lock waits: %v", err)
		}
		if waiting >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("lock waits = %d, want %d", waiting, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A registration that arrives while its token is being revoked waits for the
// revocation and then registers nothing. Otherwise a request that was already
// under way would bring the device back after its sign-in had ended.
func TestDeviceRegistrationWaitsForARevocationInFlight(t *testing.T) {
	t.Parallel()
	env := newSprintsEnv(t)
	user := mustPushProjectMember(t, env, "deviceafter")
	signIn := mustDeviceSignIn(t, env, user.ID, model.AuthTokenKindSession)
	phone := strings.Repeat("d4", 32)

	revocation, err := env.pool.Begin(env.ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = revocation.Rollback(env.ctx) }()
	if _, err := revocation.Exec(env.ctx, `UPDATE auth_tokens SET revoked_at = now() WHERE id = $1`, signIn.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	registered := make(chan error, 1)
	go func() {
		_, err := env.store.UpsertAPNsDevice(env.ctx, user.ID, signIn.ID, phone, "iPhone")
		registered <- err
	}()
	waitForDeviceLockWaits(t, env, 1)
	if err := revocation.Commit(env.ctx); err != nil {
		t.Fatalf("commit the revocation: %v", err)
	}
	if err := <-registered; !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("registration during the revocation = %v, want ErrNotFound", err)
	}
	if active, err := env.store.PushSubscriptionActive(env.ctx, user.ID, phone); err != nil || active {
		t.Fatalf("device active = %v, %v", active, err)
	}
}

// A revocation that arrives while its token is registering a device waits for
// the registration and then disables the device it made.
func TestRevocationWaitsForADeviceRegistrationInFlight(t *testing.T) {
	t.Parallel()
	env := newSprintsEnv(t)
	user := mustPushProjectMember(t, env, "devicebefore")
	signIn := mustDeviceSignIn(t, env, user.ID, model.AuthTokenKindSession)
	phone := strings.Repeat("e5", 32)
	if _, err := env.store.UpsertAPNsDevice(env.ctx, user.ID, signIn.ID, phone, "iPhone"); err != nil {
		t.Fatalf("UpsertAPNsDevice: %v", err)
	}

	// Holding the device's row stops the next registration after it has
	// locked its token and before it writes the device.
	hold, err := env.pool.Begin(env.ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	defer func() { _ = hold.Rollback(env.ctx) }()
	if _, err := hold.Exec(env.ctx, `SELECT 1 FROM push_subscriptions WHERE endpoint = $1 FOR UPDATE`, phone); err != nil {
		t.Fatalf("hold the device: %v", err)
	}
	registered := make(chan error, 1)
	go func() {
		_, err := env.store.UpsertAPNsDevice(env.ctx, user.ID, signIn.ID, phone, "iPhone")
		registered <- err
	}()
	waitForDeviceLockWaits(t, env, 1)
	revoked := make(chan error, 1)
	go func() {
		revoked <- env.store.RevokeAuthTokenForUser(env.ctx, user.ID, signIn.ID)
	}()
	waitForDeviceLockWaits(t, env, 2)
	if err := hold.Commit(env.ctx); err != nil {
		t.Fatalf("release the device: %v", err)
	}
	if err := <-registered; err != nil {
		t.Fatalf("registration: %v", err)
	}
	if err := <-revoked; err != nil {
		t.Fatalf("revocation: %v", err)
	}
	if active, err := env.store.PushSubscriptionActive(env.ctx, user.ID, phone); err != nil || active {
		t.Fatalf("device active after the revocation = %v, %v", active, err)
	}
}
