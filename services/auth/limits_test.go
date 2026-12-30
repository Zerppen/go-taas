package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authv1 "github.com/go-taas/go-taas/proto/taas/auth/v1"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/services/tenancy"
)

// newTestLimiter wires a redis limiter on a throwaway miniredis.
func newTestLimiter(t *testing.T) (*redisLimiter, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return newRedisLimiter(client), mr
}

func testAdmission(id string) admissionRequest {
	return admissionRequest{
		RequestID:    id,
		Organization: "org-a",
		Project:      "proj-a",
		User:         "user-a",
		Key:          "key-a",
		Scopes: scopeLimits{
			Organization: scopeLimit{MaxConcurrentRequests: 2},
			Project:      scopeLimit{MaxConcurrentRequests: 2},
			User:         scopeLimit{MaxConcurrentRequests: 2},
		},
		InputTokens: 30,
		MaxOutput:   30,
	}
}

// TestLimiterConcurrencyLease proves the in-flight cap: the N+1th request is
// denied, and settling one request frees exactly one slot.
func TestLimiterConcurrencyLease(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		d, err := limiter.Admit(ctx, testAdmission("req-"+string(rune('1'+i))))
		require.NoError(t, err)
		require.True(t, d.Allowed, "request %d must be admitted", i)
	}
	d, err := limiter.Admit(ctx, testAdmission("req-3"))
	require.NoError(t, err)
	assert.False(t, d.Allowed)
	assert.Equal(t, apierrors.CodeQuotaConcurrencyExceeded, d.Code)

	require.NoError(t, limiter.Settle(ctx, "org-a", "req-1", 0))
	d, err = limiter.Admit(ctx, testAdmission("req-4"))
	require.NoError(t, err)
	assert.True(t, d.Allowed, "the released slot must be reusable")
}

// TestLimiterTokenBudget proves the rolling token reservation: a second
// request that does not fit is denied, and reconciliation to the smaller
// actual usage gives the difference back.
func TestLimiterTokenBudget(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	ctx := context.Background()
	req := testAdmission("req-1")
	req.Scopes = scopeLimits{Organization: scopeLimit{MaxTokensPerMinute: 100}}

	first := req
	first.RequestID = "req-1"
	d, err := limiter.Admit(ctx, first)
	require.NoError(t, err)
	require.True(t, d.Allowed)

	second := req
	second.RequestID = "req-2"
	d, err = limiter.Admit(ctx, second)
	require.NoError(t, err)
	assert.False(t, d.Allowed, "2 x 60 reserved tokens exceeds a 100 TPM budget")
	assert.Equal(t, apierrors.CodeRateLimitExceeded, d.Code)

	// The first request really used 40 tokens: give 20 back and the next
	// request fits.
	require.NoError(t, limiter.Settle(ctx, "org-a", "req-1", 40))
	third := req
	third.RequestID = "req-3"
	d, err = limiter.Admit(ctx, third)
	require.NoError(t, err)
	assert.True(t, d.Allowed)
}

// TPM refills continuously instead of waiting for a wall-clock minute
// boundary. Redis TIME is used, so the test's fake clock can advance it.
func TestLimiterTokenBucketRefillsOverTime(t *testing.T) {
	limiter, mr := newTestLimiter(t)
	ctx := context.Background()
	req := testAdmission("req-1")
	req.Scopes = scopeLimits{Organization: scopeLimit{MaxTokensPerMinute: 100}}
	req.InputTokens = 0
	req.MaxOutput = 60

	d, err := limiter.Admit(ctx, req)
	require.NoError(t, err)
	require.True(t, d.Allowed)
	req.RequestID = "req-2"
	d, err = limiter.Admit(ctx, req)
	require.NoError(t, err)
	require.False(t, d.Allowed)
	assert.Equal(t, apierrors.CodeRateLimitExceeded, d.Code)
	assert.Greater(t, d.RetryAfter, int64(0), "a token denial must advise a retry delay")

	// Half a minute returns 50 of the 100-token budget: the next 60-token
	// request now fits. A fixed clock-minute counter would still deny it.
	mr.SetTime(time.Now().Add(30 * time.Second))
	req.RequestID = "req-3"
	d, err = limiter.Admit(ctx, req)
	require.NoError(t, err)
	assert.True(t, d.Allowed, "the rolling bucket refills between clock minutes")
}

// A personal token cap must be checked against the personal bucket, not
// against organization-wide usage that happened to consume the org bucket.
func TestLimiterPersonalTokenCapDoesNotUseOrganizationUsage(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	ctx := context.Background()

	peer := testAdmission("peer-1")
	peer.User = "user-b"
	peer.InputTokens = 0
	peer.MaxOutput = 20
	peer.Scopes = scopeLimits{
		Organization: scopeLimit{MaxTokensPerMinute: 1000},
		User:         scopeLimit{MaxTokensPerMinute: 1000},
	}
	d, err := limiter.Admit(ctx, peer)
	require.NoError(t, err)
	require.True(t, d.Allowed)

	personal := testAdmission("personal-1")
	personal.User = "user-a"
	personal.InputTokens = 0
	personal.MaxOutput = 6
	personal.Scopes = scopeLimits{
		Organization: scopeLimit{MaxTokensPerMinute: 1000},
		User:         scopeLimit{MaxTokensPerMinute: 10},
	}
	d, err = limiter.Admit(ctx, personal)
	require.NoError(t, err)
	assert.True(t, d.Allowed,
		"the user's own bucket is empty at 6 tokens, while the org bucket has used 20/1000")
}

// Every key in one admission must share the organization hash tag so the Lua
// script stays inside one Redis Cluster slot.
func TestAdmissionKeysShareTheOrganizationSlot(t *testing.T) {
	req := testAdmission("req-1")
	req.Scopes = scopeLimits{
		Organization: scopeLimit{MaxConcurrentRequests: 1, MaxTokensPerMinute: 100},
		Project:      scopeLimit{MaxConcurrentRequests: 1, MaxTokensPerMinute: 100},
		User:         scopeLimit{MaxConcurrentRequests: 1, MaxTokensPerMinute: 100},
		Member:       scopeLimit{MaxConcurrentRequests: 1, MaxTokensPerMinute: 100},
	}
	concKeys, _ := req.concurrencyKeys()
	tokenKeys, _ := req.tokenKeys()
	keys := append(append(concKeys, tokenKeys...), req.limitKey("req:"+req.RequestID))
	require.NotEmpty(t, keys)
	for _, key := range keys {
		assert.Contains(t, key, "{org-a}", "key %q must share the organization slot", key)
	}
}

// TestLimiterKeyAndTierBothApply proves independent counters: the key's own
// TPM is not relaxed by a larger tier budget.
func TestLimiterKeyAndTierBothApply(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	ctx := context.Background()
	req := testAdmission("req-1")
	req.Scopes = scopeLimits{Organization: scopeLimit{MaxTokensPerMinute: 1000}}
	req.KeyTPM = 70

	d, err := limiter.Admit(ctx, req)
	require.NoError(t, err)
	require.True(t, d.Allowed)
	req.RequestID = "req-2"
	req.KeyTPM = 70
	d, err = limiter.Admit(ctx, req)
	require.NoError(t, err)
	assert.False(t, d.Allowed, "the key's 70 TPM must deny a second 60-token request")
}

// TestLimiterInputTokenCap covers the per-request prompt cap: no Redis state is
// needed, the estimate is compared to the effective limit directly.
func TestLimiterInputTokenCap(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	req := testAdmission("req-1")
	req.Limits = dataPlaneLimits{MaxInputTokens: 20}
	req.InputTokens = 21

	d, err := limiter.Admit(context.Background(), req)
	require.NoError(t, err)
	assert.False(t, d.Allowed)
	assert.Equal(t, apierrors.CodeQuotaInputTokensExceeded, d.Code)
}

// The per-request input cap is local: it must not require Redis just because
// it is configured.
func TestLimiterInputTokenCapDoesNotNeedRedis(t *testing.T) {
	limiter, mr := newTestLimiter(t)
	mr.Close()
	req := testAdmission("req-1")
	req.Scopes = scopeLimits{}
	req.KeyTPM = 0
	req.Limits = dataPlaneLimits{MaxInputTokens: 20}
	req.InputTokens = 19

	d, err := limiter.Admit(context.Background(), req)
	require.NoError(t, err)
	assert.True(t, d.Allowed)
}

// TestLimiterFailsClosed: an unreachable Redis with a configured limit must be
// an error, never an implicit allow.
func TestLimiterFailsClosed(t *testing.T) {
	limiter, mr := newTestLimiter(t)
	ctx := context.Background()
	mr.Close()
	_, err := limiter.Admit(ctx, testAdmission("req-1"))
	require.Error(t, err)
}

// TestSettleUnknownRequestIsNoop keeps a duplicated or lost usage event cheap.
func TestSettleUnknownRequestIsNoop(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	assert.NoError(t, limiter.Settle(context.Background(), "org-a", "never-admitted", 42))
}

// fakeLimiter records admissions and decides by a fixed answer.
type fakeLimiter struct {
	decision  admissionDecision
	err       error
	settleErr error
	requests  []admissionRequest
	settled   []string
}

func (f *fakeLimiter) Admit(_ context.Context, req admissionRequest) (admissionDecision, error) {
	f.requests = append(f.requests, req)
	return f.decision, f.err
}

func (f *fakeLimiter) Settle(_ context.Context, _, requestID string, _ int64) error {
	f.settled = append(f.settled, requestID)
	return f.settleErr
}

// fakeLimitsResolver returns fixed per-tier limits.
type fakeLimitsResolver struct {
	scopes tenancy.ScopedQuota
	err    error
}

func (f fakeLimitsResolver) EffectiveQuota(context.Context, string, string, string) (tenancy.EffectiveQuota, error) {
	return f.scopes.Effective(), f.err
}

func (f fakeLimitsResolver) ScopedQuota(context.Context, string, string, string) (tenancy.ScopedQuota, error) {
	return f.scopes, f.err
}

// TestVerifyGatewayKeyAdmission covers the wiring: the resolved limits reach
// the limiter with the request identity and prompt estimate, a denial becomes
// an allowed=false verdict with the quota code, and a per-request reservation
// disables the plugin's local verdict cache.
func TestVerifyGatewayKeyAdmission(t *testing.T) {
	env := newTestService(t)
	env.svc.SetQuotaResolver(fakeLimitsResolver{scopes: tenancy.ScopedQuota{
		Organization: tenancy.QuotaLimits{
			MaxConcurrentRequests: 2, MaxTokensPerMinute: 500, MaxInputTokens: 64,
		},
	}})
	limiter := &fakeLimiter{decision: admissionDecision{Allowed: true}}
	env.svc.SetDataPlaneLimiter(limiter)
	created, err := env.svc.CreateAPIKey(orgCtx("org-a"), newCreateKeyRequest("admission"))
	require.NoError(t, err)

	resp, err := env.svc.VerifyGatewayKey(context.Background(), gatewayVerify(created.GetApiKey(), "qwen", "req-1"))
	require.NoError(t, err)
	require.True(t, resp.Allowed)
	require.NotEmpty(t, resp.AdmissionID, "the platform must issue the admission identity")
	assert.NotEqual(t, "req-1", resp.AdmissionID,
		"a caller-supplied request id must not become the admission id")
	require.Len(t, limiter.requests, 1)
	got := limiter.requests[0]
	assert.Equal(t, resp.AdmissionID, got.RequestID)
	assert.EqualValues(t, 64, got.Limits.MaxInputTokens)
	assert.EqualValues(t, 500, got.Scopes.Organization.MaxTokensPerMinute)
	assert.EqualValues(t, 2, got.Scopes.Organization.MaxConcurrentRequests)
	assert.EqualValues(t, 40, got.InputTokens, "the gateway estimate reaches the limiter")
	assert.True(t, resp.Reserve, "a limited request must not be cached")

	limiter.decision = admissionDecision{Allowed: false,
		Code: apierrors.CodeQuotaConcurrencyExceeded, Message: "too many", RetryAfter: 3}
	resp, err = env.svc.VerifyGatewayKey(context.Background(), gatewayVerify(created.GetApiKey(), "qwen", "req-2"))
	require.NoError(t, err)
	assert.False(t, resp.Allowed)
	assert.Equal(t, int(apierrors.CodeQuotaConcurrencyExceeded), resp.Code)
	assert.EqualValues(t, 3, resp.RetryAfter)

	// A limiter error is a platform failure: fail closed with an error, not a
	// verdict the caller could "fix".
	limiter.err = errors.New("redis down")
	_, err = env.svc.VerifyGatewayKey(context.Background(), gatewayVerify(created.GetApiKey(), "qwen", "req-3"))
	require.Error(t, err)

	// Settlement releases the lease by request id.
	require.NoError(t, env.svc.SettleGatewayUsage(context.Background(),
		usageFor(resp.AdmissionID, 10, 20)))
	assert.Equal(t, []string{resp.AdmissionID}, limiter.settled)
}

// TestDataPlaneLeaseTTL is a guard on the documented bound: the lease must
// outlive the longest data-plane request (route timeout 600s).
func TestDataPlaneLeaseTTL(t *testing.T) {
	assert.Greater(t, defaultLeaseTTL, 600*time.Second)
}

// The lazy limiter seam must fail closed when the shared Redis component is
// missing or exposes an unexpected handle type.
func TestDataPlaneLimiterRequiresAWaitableRedisHandle(t *testing.T) {
	_, err := (&Service{}).dataPlaneLimiter()
	require.Error(t, err)

	svc := &Service{components: &fakeComponents{
		redis: fakeRedisComponent{client: "not-a-redis-client"},
	}}
	_, err = svc.dataPlaneLimiter()
	require.Error(t, err)
}

func TestNewRequestIDIsOpaqueHex(t *testing.T) {
	id := newRequestID()
	assert.Len(t, id, 32)
	assert.NotEmpty(t, id)
}

// Settlement failures are logged and never fail the usage report.
func TestSettleUsageFailureIsBestEffort(_ *testing.T) {
	svc := &Service{}
	svc.SetDataPlaneLimiter(&fakeLimiter{settleErr: errors.New("redis down")})
	svc.settleUsage(context.Background(), "org-a", "req-1", 10)
}

func TestQuotaFallbackExpires(t *testing.T) {
	var cache quotaFallbackCache
	cache.set("org|proj|user", hotPathLimits{MaxConcurrentRequests: 5})
	_, ok := cache.get("org|proj|user")
	require.True(t, ok)

	cache.mu.Lock()
	entry := cache.entries["org|proj|user"]
	entry.expiresAt = time.Now().Add(-time.Second)
	cache.entries["org|proj|user"] = entry
	cache.mu.Unlock()
	_, ok = cache.get("org|proj|user")
	assert.False(t, ok, "an expired last-known quota must not be used")
}

// A lower personal concurrency limit must only constrain that person's own
// counter. The old effective-value copy compared it with organization-wide
// usage and denied a user whose peers happened to be busy.
func TestLimiterPersonalConcurrencyDoesNotUseOrganizationUsage(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	ctx := context.Background()

	peer := testAdmission("peer-1")
	peer.User = "user-b"
	peer.Scopes = scopeLimits{
		Organization: scopeLimit{MaxConcurrentRequests: 10},
		Project:      scopeLimit{MaxConcurrentRequests: 10},
		User:         scopeLimit{MaxConcurrentRequests: 10},
	}
	d, err := limiter.Admit(ctx, peer)
	require.NoError(t, err)
	require.True(t, d.Allowed)

	personal := testAdmission("personal-1")
	personal.User = "user-a"
	personal.Scopes = scopeLimits{
		Organization: scopeLimit{MaxConcurrentRequests: 10},
		Project:      scopeLimit{MaxConcurrentRequests: 10},
		User:         scopeLimit{MaxConcurrentRequests: 1},
	}
	d, err = limiter.Admit(ctx, personal)
	require.NoError(t, err)
	assert.True(t, d.Allowed,
		"a personal cap must not count the peer's organization-wide concurrency")
}

// The project-member tier has its own counter; a member cap in one project
// must not consume another member's budget.
func TestLimiterProjectMemberConcurrencyIsSeparate(t *testing.T) {
	limiter, _ := newTestLimiter(t)
	ctx := context.Background()
	base := testAdmission("base")
	base.Scopes = scopeLimits{
		Organization: scopeLimit{MaxConcurrentRequests: 10},
		Project:      scopeLimit{MaxConcurrentRequests: 10},
		User:         scopeLimit{MaxConcurrentRequests: 10},
		Member:       scopeLimit{MaxConcurrentRequests: 1},
	}
	d, err := limiter.Admit(ctx, base)
	require.NoError(t, err)
	require.True(t, d.Allowed)

	other := base
	other.RequestID = "other"
	other.User = "user-b"
	d, err = limiter.Admit(ctx, other)
	require.NoError(t, err)
	assert.True(t, d.Allowed, "the member counter is keyed by project and user")

	sameMember := base
	sameMember.RequestID = "base-2"
	d, err = limiter.Admit(ctx, sameMember)
	require.NoError(t, err)
	assert.False(t, d.Allowed, "the member's own budget is exhausted")
	assert.Equal(t, apierrors.CodeQuotaConcurrencyExceeded, d.Code)
}

// A quota read failure uses the last successfully resolved limits rather than
// silently reading unlimited.
func TestQuotaReadFailureUsesLastKnownLimits(t *testing.T) {
	env := newTestService(t)
	ctx := orgCtx("org-a")
	env.svc.SetQuotaResolver(fakeLimitsResolver{scopes: tenancy.ScopedQuota{
		Organization: tenancy.QuotaLimits{MaxConcurrentRequests: 7},
	}})
	first, err := env.svc.CreateAPIKey(ctx, &authv1.CreateAPIKeyRequest{Name: "first"})
	require.NoError(t, err)
	_, err = env.svc.VerifyAPIKey(context.Background(), &authv1.VerifyAPIKeyRequest{
		KeyDigest: KeyDigest(first.GetApiKey()),
	})
	require.NoError(t, err)

	env.svc.SetQuotaResolver(fakeLimitsResolver{err: assert.AnError})
	second, err := env.svc.CreateAPIKey(ctx, &authv1.CreateAPIKeyRequest{Name: "second"})
	require.NoError(t, err)
	resp, err := env.svc.VerifyAPIKey(context.Background(), &authv1.VerifyAPIKeyRequest{
		KeyDigest: KeyDigest(second.GetApiKey()),
	})
	require.NoError(t, err)
	assert.EqualValues(t, 7, resp.GetMaxConcurrentRequests(),
		"the last known cap must remain enforced during a read failure")
}

// An input-only quota is evaluated in auth without building a Redis limiter.
// The verdict must still be non-cacheable for the plugin, because the check
// depends on each request's prompt size.
func TestInputOnlyQuotaDoesNotCallRedis(t *testing.T) {
	env := newTestService(t)
	env.svc.SetQuotaResolver(fakeLimitsResolver{scopes: tenancy.ScopedQuota{
		Organization: tenancy.QuotaLimits{MaxInputTokens: 64},
	}})
	limiter := &fakeLimiter{decision: admissionDecision{Allowed: true}}
	env.svc.SetDataPlaneLimiter(limiter)
	created, err := env.svc.CreateAPIKey(orgCtx("org-a"), &authv1.CreateAPIKeyRequest{Name: "input-only"})
	require.NoError(t, err)

	resp, err := env.svc.VerifyGatewayKey(context.Background(),
		gatewayVerify(created.GetApiKey(), "qwen", "req-1"))
	require.NoError(t, err)
	require.True(t, resp.Allowed)
	assert.True(t, resp.Reserve, "the per-request prompt check must not be cached")
	assert.NotEmpty(t, resp.AdmissionID)
	assert.Empty(t, limiter.requests, "an input-only cap must not touch Redis")

	req := gatewayVerify(created.GetApiKey(), "qwen", "req-2")
	req.InputTokens = 65
	resp, err = env.svc.VerifyGatewayKey(context.Background(), req)
	require.NoError(t, err)
	assert.False(t, resp.Allowed)
	assert.Equal(t, int(apierrors.CodeQuotaInputTokensExceeded), resp.Code)
	assert.Empty(t, limiter.requests)
}
