package auth

// Data-plane admission limits (organization / project / user / key).
//
// The three limits this file enforces are cross-request budgets, so they live
// in Redis rather than in the Wasm plugin:
//
//   - max concurrent requests is a lease per scope, released by the usage
//     event (or by its TTL when the request dies without one);
//   - max tokens per minute is a rolling token bucket, sized from the
//     requested output cap plus the gateway's prompt-token estimate and
//     reconciled to the engine's actual usage at settlement;
//   - max input tokens is a per-request check against the gateway's prompt
//     estimate (the control plane never sees the body).
//
// Redis is authoritative: if it cannot answer and a limit is configured, the
// request is refused (`error` → the gateway fails closed). Billing's funds gate
// may fail open by design (AD4), but a quota cap that silently reads unlimited
// during an outage is not a cap.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
)

const (
	// limitKeyPrefix namespaces the admission counters.
	limitKeyPrefix = "taas:limit:v2:"
	// tokenStateGraceSeconds lets a bucket state outlive the longest
	// request so its reservation can still be reconciled at settlement.
	tokenStateGraceSeconds = 60
	// defaultOutputReserve is the output-token reservation when the body did
	// not carry max_tokens. It matches the billing funds default so the two
	// admissions size the same request the same way.
	defaultOutputReserve = 256
	// defaultLeaseTTL bounds an in-flight concurrency lease. It is longer
	// than the data-plane route timeout (600s) so a slow stream keeps its
	// slot; a request that dies without a usage event frees it at most this
	// many seconds later.
	defaultLeaseTTL = 900 * time.Second
)

// dataPlaneLimits are the per-request caps the admission controller enforces.
// Cross-request caps live in Scopes because each scope's counter must be
// checked against its own configured limit.
type dataPlaneLimits struct {
	MaxInputTokens int64
}

// admissionRequest is one request asking for a slot.
type admissionRequest struct {
	RequestID    string
	Organization string
	Project      string
	User         string
	Key          string
	KeyTPM       int64
	Limits       dataPlaneLimits
	Scopes       scopeLimits
	InputTokens  int64 // gateway prompt-token estimate (conservative)
	MaxOutput    int64 // requested/clamped output cap
	LeaseTTL     time.Duration
}

// admissionDecision is the outcome of one admission.
type admissionDecision struct {
	Allowed    bool
	Code       apierrors.Code
	Message    string
	RetryAfter int64
}

// dataPlaneLimiter is the seam: the Redis implementation is the production
// one, tests substitute a fake. A nil limiter disables the feature (no limits
// configured anywhere).
type dataPlaneLimiter interface {
	Admit(ctx context.Context, req admissionRequest) (admissionDecision, error)
	Settle(ctx context.Context, organizationID, requestID string, actualTokens int64) error
}

// desired reports whether any dimension would enforce something. When false no
// Redis round trip is made and the historical behaviour is preserved.
func (r admissionRequest) desired() bool {
	return r.Scopes.any() ||
		r.KeyTPM > 0 || r.Limits.MaxInputTokens > 0
}

// needsRedis reports whether the request consumes cross-request state. The
// per-request input cap is local and must not require Redis.
func (r admissionRequest) needsRedis() bool {
	return r.Scopes.any() || r.KeyTPM > 0
}

// inputDenied evaluates the per-request prompt cap without any Redis state.
func (r admissionRequest) inputDenied() (admissionDecision, bool) {
	if r.Limits.MaxInputTokens > 0 && r.InputTokens > r.Limits.MaxInputTokens {
		return admissionDecision{
			Allowed: false,
			Code:    apierrors.CodeQuotaInputTokensExceeded,
			Message: fmt.Sprintf("prompt exceeds the %d-token input limit", r.Limits.MaxInputTokens),
		}, true
	}
	return admissionDecision{}, false
}

// SetDataPlaneLimiter injects a limiter (tests, or a future non-Redis
// implementation). Production wiring leaves it nil so the Redis-backed
// limiter is built lazily from the shared components.
func (s *Service) SetDataPlaneLimiter(l dataPlaneLimiter) { s.limiter = l }

// dataPlaneLimiter lazily builds the Redis-backed limiter from the shared
// components. An absent Redis component is an error: if a limit is configured
// the request must fail closed rather than run unaccounted.
func (s *Service) dataPlaneLimiter() (dataPlaneLimiter, error) {
	if s.limiter != nil {
		return s.limiter, nil
	}
	if s.components == nil || s.components.Redis() == nil {
		return nil, apierrors.Newf(apierrors.CodeInternal, "auth: redis component unavailable for admission")
	}
	raw := s.components.Redis().Client()
	client, ok := raw.(*goredis.Client)
	if !ok {
		return nil, apierrors.Newf(apierrors.CodeInternal, "auth: unexpected redis handle type %T", raw)
	}
	s.limiter = newRedisLimiter(client)
	return s.limiter, nil
}

// reservedTokens sizes the TPM reservation: the prompt estimate plus the
// largest completion the request may produce. Actual usage replaces it at
// settlement, so the reservation only has to be an upper bound.
func (r admissionRequest) reservedTokens() int64 {
	out := r.MaxOutput
	if out <= 0 {
		out = defaultOutputReserve
	}
	return r.InputTokens + out
}

// limitKey namespaces one admission key. The organization hash tag keeps
// every key of one request in the same Redis Cluster slot.
func (r admissionRequest) limitKey(suffix string) string {
	tag := r.Organization
	if tag == "" {
		tag = "global"
	}
	return limitKeyPrefix + "{" + tag + "}:" + suffix
}

// scopeKeys builds the per-scope admission keys for one request. Scopes with a
// zero limit are skipped: an unlimited tier must not create counters.
func (r admissionRequest) concurrencyKeys() ([]string, []int64) {
	var keys []string
	var limits []int64
	add := func(scope, id string, limit int64) {
		if id == "" || limit <= 0 {
			return
		}
		keys = append(keys, r.limitKey("conc:"+scope+":"+id))
		limits = append(limits, limit)
	}
	add("org", r.Organization, r.Scopes.Organization.MaxConcurrentRequests)
	add("project", r.Project, r.Scopes.Project.MaxConcurrentRequests)
	add("user", r.User, r.Scopes.User.MaxConcurrentRequests)
	if r.Project != "" && r.User != "" {
		add("pm", r.Project+":"+r.User, r.Scopes.Member.MaxConcurrentRequests)
	}
	return keys, limits
}

// tokenKeys builds the per-scope token-bucket keys: each tier budget and the
// key's own budget are separate buckets, all of which the request must fit.
func (r admissionRequest) tokenKeys() ([]string, []int64) {
	var keys []string
	var limits []int64
	add := func(scope, id string, limit int64) {
		if id == "" || limit <= 0 {
			return
		}
		keys = append(keys, r.limitKey("tpm:"+scope+":"+id))
		limits = append(limits, limit)
	}
	add("org", r.Organization, r.Scopes.Organization.MaxTokensPerMinute)
	add("project", r.Project, r.Scopes.Project.MaxTokensPerMinute)
	add("user", r.User, r.Scopes.User.MaxTokensPerMinute)
	if r.Project != "" && r.User != "" {
		add("pm", r.Project+":"+r.User, r.Scopes.Member.MaxTokensPerMinute)
	}
	add("key", r.Key, r.KeyTPM)
	return keys, limits
}

// admitScript is the atomic admission: it prunes expired leases, checks every
// concurrency scope and every token bucket, and only then writes the lease
// and the token reservations. A partial write would leak a slot on a denied
// request.
//
// KEYS: concurrency keys, then token-bucket keys, then the reservation key.
// ARGV: request id, lease ttl seconds, token-state ttl seconds, concurrency
// count, token-bucket count, concurrency limits..., token limits..., token
// reservations..., concurrency keys csv, token key:reserve csv pairs.
//
// Token state is tokens_milli,last_ms,limit. The bucket refills at limit per
// minute and caps at limit, so it is a rolling rate rather than a clock-minute
// counter.
var admitScript = goredis.NewScript(`
local req = ARGV[1]
local ttl = tonumber(ARGV[2])
local tokenTTL = tonumber(ARGV[3])
local concN = tonumber(ARGV[4])
local tpmN = tonumber(ARGV[5])
local t = redis.call('TIME')
local now = tonumber(t[1]) + tonumber(t[2]) / 1000000
local nowMs = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
for i = 1, concN do
  local key = KEYS[i]
  redis.call('ZREMRANGEBYSCORE', key, '-inf', now)
  local limit = tonumber(ARGV[5 + i])
  if redis.call('ZCARD', key) >= limit then
    return {0, i, 1, 1}
  end
end
local tbase = 5 + concN
local rbase = tbase + tpmN
local tpmLimits = {}
local tpmTokens = {}
for i = 1, tpmN do
  local key = KEYS[concN + i]
  local limit = tonumber(ARGV[tbase + i])
  local reserve = tonumber(ARGV[rbase + i])
  tpmLimits[i] = limit
  local cap = limit * 1000
  local tokens = cap
  local last = nowMs
  local raw = redis.call('GET', key)
  if raw then
    local parts = {}
    for tok in string.gmatch(raw, '[^,]+') do
      parts[#parts + 1] = tok
    end
    if #parts >= 2 then
      tokens = tonumber(parts[1]) or tokens
      last = tonumber(parts[2]) or nowMs
    end
  end
  local elapsed = nowMs - last
  if elapsed < 0 then elapsed = 0 end
  tokens = tokens + elapsed * cap / 60000
  if tokens > cap then tokens = cap end
  tokens = math.floor(tokens)
  local reserveMilli = reserve * 1000
  if tokens < reserveMilli then
    local waitMs = 0
    if cap > 0 then
      waitMs = math.ceil((reserveMilli - tokens) * 60000 / cap)
    end
    local retry = math.ceil(waitMs / 1000)
    if retry < 1 then retry = 1 end
    return {0, concN + i, 2, retry}
  end
  tpmTokens[i] = tokens - reserveMilli
end
local rk = KEYS[concN + tpmN + 1]
local specBase = rbase + tpmN
local concCSV = ARGV[specBase + 1]
local tpmCSV = ARGV[specBase + 2]
for i = 1, concN do
  local key = KEYS[i]
  redis.call('ZADD', key, now + ttl, req)
  redis.call('EXPIRE', key, tokenTTL)
end
for i = 1, tpmN do
  local key = KEYS[concN + i]
  local value = tostring(tpmTokens[i]) .. ',' .. tostring(nowMs) .. ',' .. tostring(tpmLimits[i])
  redis.call('SET', key, value, 'PX', tokenTTL * 1000)
end
redis.call('HSET', rk, 'conc', concCSV, 'tpm', tpmCSV)
redis.call('EXPIRE', rk, tokenTTL)
return {1, 0, 0, 0}
`)

// settleScript releases the lease and reconciles the token reservations with
// the engine's actual usage. A negative delta gives back what the request did
// not use; a bucket whose state already expired has nothing to reconcile.
//
// KEYS: reservation key. ARGV: request id, actual tokens.
var settleScript = goredis.NewScript(`
local rk = KEYS[1]
local req = ARGV[1]
local actual = tonumber(ARGV[2])
local conc = redis.call('HGET', rk, 'conc')
local tpm = redis.call('HGET', rk, 'tpm')
if not conc then return 0 end
for key in string.gmatch(conc, '[^|]+') do
  redis.call('ZREM', key, req)
end
if tpm then
  local parts = {}
  for tok in string.gmatch(tpm, '[^|]+') do
    parts[#parts + 1] = tok
  end
  for i = 1, #parts, 2 do
    local key = parts[i]
    local reserved = tonumber(parts[i + 1]) or 0
    if redis.call('EXISTS', key) == 1 then
      local raw = redis.call('GET', key)
      local state = {}
      for tok in string.gmatch(raw or '', '[^,]+') do
        state[#state + 1] = tok
      end
      local tokens = tonumber(state[1]) or 0
      local last = tonumber(state[2]) or 0
      local limit = tonumber(state[3]) or 0
      local t = redis.call('TIME')
      local nowMs = tonumber(t[1]) * 1000 + math.floor(tonumber(t[2]) / 1000)
      local elapsed = nowMs - last
      if elapsed < 0 then elapsed = 0 end
      if limit > 0 then
        tokens = tokens + elapsed * limit * 1000 / 60000
        local cap = limit * 1000
        if tokens > cap then tokens = cap end
      end
      tokens = math.floor(tokens)
      tokens = tokens + (reserved - actual) * 1000
      if limit > 0 then
        local cap = limit * 1000
        if tokens > cap then tokens = cap end
      end
      local ttlMs = redis.call('PTTL', key)
      local value = tostring(tokens) .. ',' .. tostring(nowMs) .. ',' .. tostring(limit)
      redis.call('SET', key, value)
      if ttlMs > 0 then
        redis.call('PEXPIRE', key, ttlMs)
      end
    end
  end
end
redis.call('DEL', rk)
return 1
`)

// redisLimiter implements dataPlaneLimiter on the shared Redis client.
type redisLimiter struct {
	client   *goredis.Client
	leaseTTL time.Duration
}

func newRedisLimiter(client *goredis.Client) *redisLimiter {
	return &redisLimiter{client: client, leaseTTL: defaultLeaseTTL}
}

// Admit enforces every configured scope atomically.
func (l *redisLimiter) Admit(ctx context.Context, req admissionRequest) (admissionDecision, error) {
	if !req.desired() {
		return admissionDecision{Allowed: true}, nil
	}
	if req.RequestID == "" {
		req.RequestID = newRequestID()
	}
	ttl := req.LeaseTTL
	if ttl <= 0 {
		ttl = l.leaseTTL
	}
	// The input-token check needs no Redis state: it is a per-request bound.
	if decision, denied := req.inputDenied(); denied {
		return decision, nil
	}
	if !req.needsRedis() {
		return admissionDecision{Allowed: true}, nil
	}
	concKeys, concLimits := req.concurrencyKeys()
	tpmKeys, tpmLimits := req.tokenKeys()
	tokenTTL := int64(ttl.Seconds()) + tokenStateGraceSeconds
	args := make([]any, 0, 8+len(concLimits)+2*len(tpmLimits)+2)
	args = append(args, req.RequestID, int64(ttl.Seconds()), tokenTTL,
		len(concKeys), len(tpmKeys))
	for _, v := range concLimits {
		args = append(args, v)
	}
	for _, v := range tpmLimits {
		args = append(args, v)
	}
	reserve := req.reservedTokens()
	for range tpmLimits {
		args = append(args, reserve)
	}
	concCSV := strings.Join(concKeys, "|")
	tpmCSV := make([]string, 0, 2*len(tpmKeys))
	for i, key := range tpmKeys {
		tpmCSV = append(tpmCSV, key, fmt.Sprintf("%d", reserve))
		_ = i
	}
	args = append(args, concCSV, strings.Join(tpmCSV, "|"))
	keys := append(append(append([]string{}, concKeys...), tpmKeys...),
		req.limitKey("req:"+req.RequestID))
	res, err := admitScript.Run(ctx, l.client, keys, args...).Int64Slice()
	if err != nil {
		return admissionDecision{}, err
	}
	if len(res) >= 2 && res[0] == 1 {
		return admissionDecision{Allowed: true}, nil
	}
	kind := int64(0)
	retryAfter := int64(0)
	if len(res) >= 3 {
		kind = res[2]
	}
	if len(res) >= 4 {
		retryAfter = res[3]
	}
	switch kind {
	case 2:
		return admissionDecision{
			Allowed:    false,
			Code:       apierrors.CodeRateLimitExceeded,
			Message:    "token-per-minute limit exceeded",
			RetryAfter: retryAfter,
		}, nil
	default:
		return admissionDecision{
			Allowed:    false,
			Code:       apierrors.CodeQuotaConcurrencyExceeded,
			Message:    "concurrent request limit exceeded",
			RetryAfter: 1,
		}, nil
	}
}

// Settle releases the request's lease and reconciles its token reservation.
func (l *redisLimiter) Settle(ctx context.Context, organizationID, requestID string, actualTokens int64) error {
	if requestID == "" {
		return nil
	}
	tag := organizationID
	if tag == "" {
		tag = "global"
	}
	_, err := settleScript.Run(ctx, l.client,
		[]string{limitKeyPrefix + "{" + tag + "}:req:" + requestID},
		requestID, actualTokens).Result()
	return err
}

// newRequestID returns a random uuid-shaped id for the rare request that
// reaches admission without one (the gateway always sends one).
func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("req-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// adjudicate runs the limiter and maps its outcome. A limiter error is a
// platform failure: the caller fails closed rather than admitting an
// unaccounted request.
func (s *Service) adjudicate(ctx context.Context, req admissionRequest) (admissionDecision, error) {
	limiter, err := s.dataPlaneLimiter()
	if err != nil {
		return admissionDecision{}, err
	}
	if limiter == nil {
		return admissionDecision{Allowed: true}, nil
	}
	decision, err := limiter.Admit(ctx, req)
	if err != nil {
		logger.S().Errorw("auth: data-plane admission failed", "request_id", req.RequestID,
			"org", req.Organization, "err", err)
		return admissionDecision{}, apierrors.Wrap(apierrors.CodeInternal, err,
			"auth: admission unavailable")
	}
	return decision, nil
}

// settleUsage is the usage-event half of admission. Best effort: the lease TTL
// is the safety net, so a settlement failure is logged and never fails the
// usage report.
func (s *Service) settleUsage(ctx context.Context, organizationID, requestID string, tokens int64) {
	limiter, err := s.dataPlaneLimiter()
	if err != nil || limiter == nil {
		return
	}
	if err := limiter.Settle(ctx, organizationID, requestID, tokens); err != nil {
		logger.S().Warnw("auth: data-plane lease settlement failed", "request_id", requestID, "err", err)
	}
}
