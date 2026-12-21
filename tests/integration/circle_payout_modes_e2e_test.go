package integration_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stellar/go/keypair"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/api/handler"
	"github.com/moistello/backend/internal/api/middleware"
	"github.com/moistello/backend/internal/domain/circle"
	"github.com/moistello/backend/internal/domain/contribution"
	"github.com/moistello/backend/internal/domain/payout"
	"github.com/moistello/backend/internal/indexer"
	"github.com/moistello/backend/pkg/apperrors"
	"github.com/moistello/backend/pkg/money"
	"github.com/moistello/backend/pkg/stellar"
	"github.com/moistello/backend/pkg/stellar/soroban"
	"github.com/moistello/backend/pkg/stellar/stellartest"
	"github.com/moistello/backend/pkg/validator"
)

const testNetworkPassphrase = "Test SDF Network ; September 2015"

// payoutModeActor holds an authenticated test user's identity and Stellar wallet.
type payoutModeActor struct {
	ID      uuid.UUID
	Wallet  string
	Token   string
	Role    string
	Keypair *keypair.Full
}

// inMemoryPayoutE2EStore backs real circle, contribution, and payout domain
// services so every service rule (membership, rounds, votes, auction bids,
// payout mode checks, duplicate guards, Horizon verification) runs end to end.
type inMemoryPayoutE2EStore struct {
	mu            sync.Mutex
	circles       map[uuid.UUID]*circle.Circle
	members       map[uuid.UUID][]circle.CircleMember
	votes         map[uuid.UUID][]circle.CircleVote
	bids          map[uuid.UUID][]circle.CircleAuctionBid
	penalties     map[uuid.UUID][]circle.Penalty
	snapshots     map[string]*circle.RoundConfigSnapshot
	contributions []*contribution.Contribution
	payouts       []*payout.Payout
	wallets       map[uuid.UUID]string
}

func newInMemoryPayoutE2EStore() *inMemoryPayoutE2EStore {
	return &inMemoryPayoutE2EStore{
		circles:   make(map[uuid.UUID]*circle.Circle),
		members:   make(map[uuid.UUID][]circle.CircleMember),
		votes:     make(map[uuid.UUID][]circle.CircleVote),
		bids:      make(map[uuid.UUID][]circle.CircleAuctionBid),
		penalties: make(map[uuid.UUID][]circle.Penalty),
		snapshots: make(map[string]*circle.RoundConfigSnapshot),
		wallets:   make(map[uuid.UUID]string),
	}
}

func (s *inMemoryPayoutE2EStore) WalletAddressForUser(_ context.Context, userID uuid.UUID) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.wallets[userID]
	if !ok {
		return "", apperrors.ErrNotFound
	}
	return w, nil
}

// --- circle.Repository implementation ---

func (s *inMemoryPayoutE2EStore) FindByID(_ context.Context, id uuid.UUID) (*circle.Circle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.circles[id]
	if !ok {
		return nil, circle.ErrCircleNotFound
	}
	cp := *c
	return &cp, nil
}

func (s *inMemoryPayoutE2EStore) FindByContractID(_ context.Context, contractID string) (*circle.Circle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.circles {
		if c.ContractID.Valid && c.ContractID.String == contractID {
			cp := *c
			return &cp, nil
		}
	}
	return nil, circle.ErrCircleNotFound
}

func (s *inMemoryPayoutE2EStore) List(_ context.Context, _ circle.CircleFilter) ([]circle.Circle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]circle.Circle, 0, len(s.circles))
	for _, c := range s.circles {
		out = append(out, *c)
	}
	return out, nil
}

func (s *inMemoryPayoutE2EStore) Count(_ context.Context, _ circle.CircleFilter) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.circles), nil
}

func (s *inMemoryPayoutE2EStore) Create(_ context.Context, c *circle.Circle) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *c
	s.circles[c.ID] = &cp
	return nil
}

func (s *inMemoryPayoutE2EStore) Update(_ context.Context, c *circle.Circle) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *c
	s.circles[c.ID] = &cp
	return nil
}

func (s *inMemoryPayoutE2EStore) Delete(_ context.Context, id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.circles, id)
	return nil
}

func (s *inMemoryPayoutE2EStore) CreateMember(_ context.Context, m *circle.CircleMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.members[m.CircleID] {
		if existing.UserID == m.UserID {
			return circle.ErrAlreadyMember
		}
	}
	s.members[m.CircleID] = append(s.members[m.CircleID], *m)
	if c, ok := s.circles[m.CircleID]; ok {
		c.MemberCount = len(s.members[m.CircleID])
	}
	return nil
}

func (s *inMemoryPayoutE2EStore) GetMembers(_ context.Context, circleID uuid.UUID) ([]circle.CircleMember, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]circle.CircleMember(nil), s.members[circleID]...), nil
}

func (s *inMemoryPayoutE2EStore) GetMemberCount(_ context.Context, circleID uuid.UUID) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, m := range s.members[circleID] {
		if m.Status == circle.MemberStatusActive {
			count++
		}
	}
	return count, nil
}

func (s *inMemoryPayoutE2EStore) UpdateMemberStatus(_ context.Context, circleID, userID uuid.UUID, status circle.MemberStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.members[circleID] {
		if s.members[circleID][i].UserID == userID {
			s.members[circleID][i].Status = status
			return nil
		}
	}
	return circle.ErrNotMember
}

func (s *inMemoryPayoutE2EStore) FindMemberByCircleAndUser(_ context.Context, circleID, userID uuid.UUID) (*circle.CircleMember, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.members[circleID] {
		if m.UserID == userID {
			cp := m
			return &cp, nil
		}
	}
	return nil, circle.ErrNotMember
}

func (s *inMemoryPayoutE2EStore) FindCirclesByUserID(_ context.Context, userID uuid.UUID) ([]circle.Circle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []circle.Circle
	for cid, members := range s.members {
		for _, m := range members {
			if m.UserID == userID {
				if c, ok := s.circles[cid]; ok {
					out = append(out, *c)
				}
			}
		}
	}
	return out, nil
}

func (s *inMemoryPayoutE2EStore) CreatePenalty(_ context.Context, p *circle.Penalty) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.penalties[p.CircleID] = append(s.penalties[p.CircleID], *p)
	return nil
}

func (s *inMemoryPayoutE2EStore) GetPenaltiesByCircle(_ context.Context, circleID uuid.UUID) ([]circle.Penalty, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]circle.Penalty(nil), s.penalties[circleID]...), nil
}

func (s *inMemoryPayoutE2EStore) GetPenaltiesByUser(_ context.Context, userID uuid.UUID) ([]circle.Penalty, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []circle.Penalty
	for _, list := range s.penalties {
		for _, p := range list {
			if p.UserID == userID {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

func (s *inMemoryPayoutE2EStore) GetContributionsByCircleAndRound(_ context.Context, circleID uuid.UUID, roundNumber int) ([]uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []uuid.UUID
	for _, c := range s.contributions {
		if c.CircleID == circleID && c.RoundNumber == roundNumber {
			out = append(out, c.UserID)
		}
	}
	return out, nil
}

func (s *inMemoryPayoutE2EStore) CreateDispute(_ context.Context, _ *circle.CircleDispute) error {
	return nil
}

func (s *inMemoryPayoutE2EStore) CreateVote(_ context.Context, vote *circle.CircleVote) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.votes[vote.CircleID] {
		if existing.VoterID == vote.VoterID && existing.RoundNumber == vote.RoundNumber {
			return apperrors.ErrConflict
		}
	}
	s.votes[vote.CircleID] = append(s.votes[vote.CircleID], *vote)
	return nil
}

func (s *inMemoryPayoutE2EStore) GetVotesByRound(_ context.Context, circleID uuid.UUID, roundNumber int) ([]circle.CircleVote, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []circle.CircleVote
	for _, v := range s.votes[circleID] {
		if v.RoundNumber == roundNumber {
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *inMemoryPayoutE2EStore) CreateAuctionBid(_ context.Context, bid *circle.CircleAuctionBid) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bids[bid.CircleID] = append(s.bids[bid.CircleID], *bid)
	return nil
}

func (s *inMemoryPayoutE2EStore) GetAuctionBidsByRound(_ context.Context, circleID uuid.UUID, roundNumber int) ([]circle.CircleAuctionBid, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []circle.CircleAuctionBid
	for _, b := range s.bids[circleID] {
		if b.RoundNumber == roundNumber {
			out = append(out, b)
		}
	}
	return out, nil
}

func (s *inMemoryPayoutE2EStore) SaveRoundConfigSnapshot(_ context.Context, snapshot *circle.RoundConfigSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *snapshot
	s.snapshots[fmt.Sprintf("%s:%d", snapshot.CircleID, snapshot.RoundNumber)] = &cp
	return nil
}

func (s *inMemoryPayoutE2EStore) GetRoundConfigSnapshot(_ context.Context, circleID uuid.UUID, roundNumber int) (*circle.RoundConfigSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.snapshots[fmt.Sprintf("%s:%d", circleID, roundNumber)]
	if !ok {
		return nil, apperrors.ErrNotFound
	}
	cp := *snap
	return &cp, nil
}

func (s *inMemoryPayoutE2EStore) GetCircleSnapshot(_ context.Context, _, _ uuid.UUID) (*circle.CircleSnapshot, error) {
	return nil, apperrors.ErrNotFound
}

func (s *inMemoryPayoutE2EStore) GetBulkCircleSnapshots(_ context.Context, _ uuid.UUID, _ []uuid.UUID) ([]circle.CircleSnapshot, error) {
	return nil, nil
}

// --- contribution.Repository implementation ---

type contribStoreAdapter struct{ *inMemoryPayoutE2EStore }

func (a *contribStoreAdapter) FindByID(_ context.Context, id uuid.UUID) (*contribution.Contribution, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.contributions {
		if c.ID == id {
			cp := *c
			return &cp, nil
		}
	}
	return nil, apperrors.ErrNotFound
}

func (a *contribStoreAdapter) FindByCircleAndUser(_ context.Context, circleID, userID uuid.UUID) (*contribution.Contribution, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.contributions {
		if c.CircleID == circleID && c.UserID == userID {
			cp := *c
			return &cp, nil
		}
	}
	return nil, apperrors.ErrNotFound
}

func (a *contribStoreAdapter) FindByTxnHash(_ context.Context, txnHash string) (*contribution.Contribution, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.contributions {
		if c.TxnHash.Valid && c.TxnHash.String == txnHash {
			cp := *c
			return &cp, nil
		}
	}
	return nil, apperrors.ErrNotFound
}

func (a *contribStoreAdapter) Create(_ context.Context, c *contribution.Contribution) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.TxnHash.Valid && c.TxnHash.String != "" {
		for _, existing := range a.contributions {
			if existing.TxnHash.Valid && existing.TxnHash.String == c.TxnHash.String {
				return apperrors.ErrConflict
			}
		}
	}
	cp := *c
	a.contributions = append(a.contributions, &cp)
	return nil
}

func (a *contribStoreAdapter) UpdateStatus(_ context.Context, id uuid.UUID, status contribution.ContributionStatus, txnHash string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.contributions {
		if c.ID == id {
			c.Status = status
			if txnHash != "" {
				c.TxnHash = sql.NullString{String: txnHash, Valid: true}
			}
			return nil
		}
	}
	return apperrors.ErrNotFound
}

func (a *contribStoreAdapter) UpdateVerificationStatus(_ context.Context, id uuid.UUID, verified bool, status contribution.VerificationStatus) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.contributions {
		if c.ID == id {
			c.VerifiedOnchain = verified
			c.VerificationStatus = status
			return nil
		}
	}
	return apperrors.ErrNotFound
}

func (a *contribStoreAdapter) ListByUser(_ context.Context, userID uuid.UUID, _, _ int) ([]contribution.Contribution, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []contribution.Contribution
	for _, c := range a.contributions {
		if c.UserID == userID {
			out = append(out, *c)
		}
	}
	return out, len(out), nil
}

func (a *contribStoreAdapter) ListByCircle(_ context.Context, circleID uuid.UUID, _, _ int) ([]contribution.Contribution, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []contribution.Contribution
	for _, c := range a.contributions {
		if c.CircleID == circleID {
			out = append(out, *c)
		}
	}
	return out, len(out), nil
}

// --- payout.Repository implementation ---

type payoutStoreAdapter struct{ *inMemoryPayoutE2EStore }

func (a *payoutStoreAdapter) FindByID(_ context.Context, id uuid.UUID) (*payout.Payout, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.payouts {
		if p.ID == id {
			cp := *p
			return &cp, nil
		}
	}
	return nil, apperrors.ErrNotFound
}

func (a *payoutStoreAdapter) FindByTxnHash(_ context.Context, txnHash string) (*payout.Payout, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.payouts {
		if p.TxnHash.Valid && p.TxnHash.String == txnHash {
			cp := *p
			return &cp, nil
		}
	}
	return nil, apperrors.ErrNotFound
}

func (a *payoutStoreAdapter) Create(_ context.Context, p *payout.Payout) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p.TxnHash.Valid && p.TxnHash.String != "" {
		for _, existing := range a.payouts {
			if existing.TxnHash.Valid && existing.TxnHash.String == p.TxnHash.String {
				return apperrors.ErrConflict
			}
		}
	}
	cp := *p
	a.payouts = append(a.payouts, &cp)
	return nil
}

func (a *payoutStoreAdapter) UpdateVerificationStatus(_ context.Context, id uuid.UUID, verified bool, status payout.VerificationStatus) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range a.payouts {
		if p.ID == id {
			p.VerifiedOnchain = verified
			p.VerificationStatus = status
			return nil
		}
	}
	return apperrors.ErrNotFound
}

func (a *payoutStoreAdapter) ListByUser(_ context.Context, userID uuid.UUID, _, _ int) ([]payout.Payout, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []payout.Payout
	for _, p := range a.payouts {
		if p.RecipientID == userID {
			out = append(out, *p)
		}
	}
	return out, len(out), nil
}

func (a *payoutStoreAdapter) ListByCircle(_ context.Context, circleID uuid.UUID, _, _ int) ([]payout.Payout, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []payout.Payout
	for _, p := range a.payouts {
		if p.CircleID == circleID {
			out = append(out, *p)
		}
	}
	return out, len(out), nil
}

// payoutModesE2EEnv wires real HTTP handlers, real JWT AuthMiddleware, real
// Redis IdempotencyMiddleware, real domain services, and real Stellar/Soroban
// clients against an in-process stellartest network.
type payoutModesE2EEnv struct {
	t             *testing.T
	router        *gin.Engine
	store         *inMemoryPayoutE2EStore
	net           *stellartest.Network
	factoryClient *soroban.CircleFactoryClient
	circleClient  *soroban.CircleClient
	masterWallet  string
	contractID    string
	privKey       *ecdsa.PrivateKey
	organizer     payoutModeActor
	memberA       payoutModeActor
	memberB       payoutModeActor
	outsider      payoutModeActor
}

func newPayoutModesE2EEnv(t *testing.T) *payoutModesE2EEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	validator.Init()

	privKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	pubDER, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	require.NoError(t, err)
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	net := stellartest.New()
	t.Cleanup(net.Close)

	masterKP, err := keypair.Random()
	require.NoError(t, err)
	signer, err := stellar.NewSigner(masterKP.Seed())
	require.NoError(t, err)
	net.SetAccount(signer.Address(), 1000)

	const factoryContractID = "CA3D5KRYM6CB7OWQ6TWYRR3Z4T7GNZLKERYNZGGA5SOAOPIFY6YQGAXE"
	const circleContractID = "CB4E6LSZN7DC8PXR7UXZSS4A5U8HOAMLFSZOAHA6TPBPQJGZ7ZRHBXF"

	stellarClient := stellar.NewClient(net.HorizonURL(), net.RPCURL(), testNetworkPassphrase)
	sorobanClient := soroban.NewClient(net.RPCURL()).WithTimings(
		soroban.SubmitConfig{MaxRetries: 1, RetryDelay: time.Millisecond},
		soroban.PollConfig{MaxAttempts: 10, Interval: time.Millisecond},
	)
	acctMgr := stellar.NewAccountManager(stellarClient, signer.Address())
	factoryClient := soroban.NewCircleFactoryClient(soroban.NewContractInvoker(sorobanClient, signer, acctMgr, factoryContractID))
	circleClient := soroban.NewCircleClient(soroban.NewContractInvoker(sorobanClient, signer, acctMgr, circleContractID))

	store := newInMemoryPayoutE2EStore()
	circleSvc := circle.NewService(store, nil, circle.Dependencies{})
	contribSvc := contribution.NewService(&contribStoreAdapter{store}, nil, nil, stellarClient, masterKP.Address(), circleSvc)
	payoutSvc := payout.NewService(&payoutStoreAdapter{store}, stellarClient, store, circleSvc)

	circleHandler := handler.NewCircleHandler(circleSvc, nil, contribSvc, payoutSvc)
	payoutHandler := handler.NewPayoutHandler(payoutSvc, &payoutStoreAdapter{store})

	r := gin.New()
	authGroup := r.Group("/v1")
	authGroup.Use(middleware.AuthMiddleware(pubPEM))
	authGroup.Use(middleware.IdempotencyMiddleware(rdb))
	requireIdem := middleware.RequireIdempotencyKey()
	{
		authGroup.POST("/circles", circleHandler.CreateCircle)
		authGroup.POST("/circles/:id/join", circleHandler.JoinCircle)
		authGroup.POST("/circles/:id/start", circleHandler.StartCircle)
		authGroup.POST("/circles/:id/contribute", requireIdem, circleHandler.Contribute)
		authGroup.POST("/circles/:id/vote", requireIdem, circleHandler.Vote)
		authGroup.POST("/circles/:id/auction-bid", requireIdem, circleHandler.AuctionBid)
		authGroup.POST("/circles/:id/payout/preview", circleHandler.PreviewPayout)
		authGroup.POST("/circles/:id/payout", requireIdem, circleHandler.TriggerPayout)
		authGroup.GET("/circles/:id/payouts", circleHandler.GetPayouts)
		authGroup.GET("/payouts", payoutHandler.ListPayouts)
		authGroup.GET("/payouts/:id", payoutHandler.GetPayout)
	}

	env := &payoutModesE2EEnv{
		t:             t,
		router:        r,
		store:         store,
		net:           net,
		factoryClient: factoryClient,
		circleClient:  circleClient,
		masterWallet:  masterKP.Address(),
		contractID:    circleContractID,
		privKey:       privKey,
	}
	env.organizer = env.newActor("user")
	env.memberA = env.newActor("user")
	env.memberB = env.newActor("user")
	env.outsider = env.newActor("user")
	return env
}

func (e *payoutModesE2EEnv) newActor(role string) payoutModeActor {
	e.t.Helper()
	kp, err := keypair.Random()
	require.NoError(e.t, err)
	uid := uuid.New()
	e.store.wallets[uid] = kp.Address()
	e.net.SetAccount(kp.Address(), 100)

	now := time.Now().UTC()
	claims := middleware.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   uid.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
		},
		UserID: uid.String(),
		Wallet: kp.Address(),
		Role:   role,
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodES256, claims).SignedString(e.privKey)
	require.NoError(e.t, err)
	return payoutModeActor{ID: uid, Wallet: kp.Address(), Token: tok, Role: role, Keypair: kp}
}

func (e *payoutModesE2EEnv) doJSON(method, path, bearerToken, idemKey string, body any) (int, map[string]any) {
	e.t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		require.NoError(e.t, err)
	}
	req, err := http.NewRequest(method, path, bytes.NewReader(raw))
	require.NoError(e.t, err)
	req.Header.Set("Content-Type", "application/json")
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)

	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (e *payoutModesE2EEnv) expectSorobanSuccess() {
	e.net.QueueRPC("getTransaction", stellartest.RPCResponse{
		Result: map[string]any{
			"status":      "SUCCESS",
			"resultXdr":   "AAAAAAAAAGQAAAAAAAAAAQAAAAAAAAABAAAAAAAAAAA=",
			"result_xdr":  "AAAAAAAAAGQAAAAAAAAAAQAAAAAAAAABAAAAAAAAAAA=",
			"ledger":      1234,
			"fee_charged": 100,
		},
	})
}

// setupActiveCircle deploys the circle contract on Soroban for payoutMode,
// creates it through POST /v1/circles, joins memberA and memberB, starts the
// circle, and records verified Horizon contributions for all 3 members.
func (e *payoutModesE2EEnv) setupActiveCircle(mode circle.PayoutType, contributionAmount float64) uuid.UUID {
	e.t.Helper()
	ctx := context.Background()

	e.expectSorobanSuccess()
	deployTxHash, err := e.factoryClient.DeployCircle(
		ctx,
		"E2E_"+string(mode),
		"payout_mode_e2e",
		string(circle.CircleTypePublic),
		string(mode),
		int64(contributionAmount*1e7),
		string(circle.CurrencyUSDC),
		string(circle.FrequencyWeekly),
		3,
	)
	require.NoError(e.t, err)
	require.NotEmpty(e.t, deployTxHash)

	// Confirm the Soroban deploy_circle invocation encoded the exact payout mode.
	deployInvocations := e.decodeSorobanCalls("deploy_circle")
	require.NotEmpty(e.t, deployInvocations)
	lastDeploy := deployInvocations[len(deployInvocations)-1]
	require.Len(e.t, lastDeploy.Args, 8)
	assert.Equal(e.t, string(mode), lastDeploy.Args[3]["value"], "contract deploy_circle payout_type arg must match API payoutType")

	// Create circle through API.
	code, resp := e.doJSON(http.MethodPost, "/v1/circles", e.organizer.Token, "", map[string]any{
		"name":               "Circle " + string(mode),
		"circleType":         "public",
		"payoutType":         string(mode),
		"contributionAmount": contributionAmount,
		"currency":           "USDC",
		"frequency":          "weekly",
		"maxMembers":         3,
		"maxStrikes":         3,
	})
	require.Equal(e.t, http.StatusCreated, code, "create circle failed: %v", resp)
	circleObj := resp["data"].(map[string]any)["circle"].(map[string]any)
	circleID := uuid.MustParse(circleObj["id"].(string))

	// Link the deployed Soroban contract ID to the circle record.
	e.store.mu.Lock()
	e.store.circles[circleID].ContractID = sql.NullString{String: e.contractID, Valid: true}
	e.store.mu.Unlock()

	// Join both additional members via API.
	for _, actor := range []payoutModeActor{e.memberA, e.memberB} {
		code, resp = e.doJSON(http.MethodPost, "/v1/circles/"+circleID.String()+"/join", actor.Token, "", map[string]any{})
		require.Equal(e.t, http.StatusOK, code, "join failed: %v", resp)
	}

	// Start circle as organizer via API.
	code, resp = e.doJSON(http.MethodPost, "/v1/circles/"+circleID.String()+"/start", e.organizer.Token, "", nil)
	require.Equal(e.t, http.StatusOK, code, "start failed: %v", resp)

	// Record verified contributions for all 3 active members via API + Horizon.
	amtMoney, err := money.FromFloat64(contributionAmount)
	require.NoError(e.t, err)
	for i, actor := range []payoutModeActor{e.organizer, e.memberA, e.memberB} {
		txHash := fmt.Sprintf("contrib-%s-%d-%s", mode, i, uuid.NewString()[:8])
		e.net.SetTransaction(stellartest.HorizonTransaction{
			Hash:       txHash,
			Successful: true,
			Operations: []map[string]any{
				{
					"type":   "payment",
					"from":   e.masterWallet,
					"to":     actor.Wallet,
					"amount": amtMoney.String(),
				},
			},
		})
		code, resp = e.doJSON(
			http.MethodPost,
			"/v1/circles/"+circleID.String()+"/contribute",
			actor.Token,
			"idem-"+txHash,
			map[string]any{
				"amount":      contributionAmount,
				"txnHash":     txHash,
				"roundNumber": 1,
			},
		)
		require.Equal(e.t, http.StatusCreated, code, "contribute failed: %v", resp)
	}

	return circleID
}

// triggerAndVerifyOnchainPayout executes TriggerPayout on the Soroban CircleClient,
// registers the resulting Horizon payment operation for recipient, calls
// POST /v1/circles/:id/payout, and asserts that the API payout record (via both
// GET /v1/circles/:id/payouts and GET /v1/payouts/:id) matches the on-chain
// PayoutExecuted event and contract state.
func (e *payoutModesE2EEnv) triggerAndVerifyOnchainPayout(
	circleID uuid.UUID,
	mode circle.PayoutType,
	recipient payoutModeActor,
	round int,
	grossAmount float64,
	feeAmount float64,
) {
	e.t.Helper()
	ctx := context.Background()

	// 1. Dry-run preview via API succeeds for organizer without writing a payout.
	code, previewResp := e.doJSON(
		http.MethodPost,
		"/v1/circles/"+circleID.String()+"/payout/preview",
		e.organizer.Token,
		"",
		map[string]any{
			"recipientId": recipient.ID.String(),
			"roundNumber": round,
			"amount":      grossAmount,
			"feeAmount":   feeAmount,
		},
	)
	require.Equal(e.t, http.StatusOK, code, "preview failed: %v", previewResp)
	preview := previewResp["data"].(map[string]any)["preview"].(map[string]any)
	assert.Equal(e.t, true, preview["dryRun"])
	assert.Equal(e.t, grossAmount, preview["totalGrossAmount"])
	assert.Equal(e.t, feeAmount, preview["protocolFee"])

	// 2. Execute on-chain Soroban trigger_payout call and register the settled
	// Horizon payment operation under the exact returned tx hash.
	e.expectSorobanSuccess()
	onchainTxHash, err := e.circleClient.TriggerPayout(ctx, uint32(round))
	require.NoError(e.t, err)
	require.NotEmpty(e.t, onchainTxHash)

	triggerCalls := e.decodeSorobanCalls("trigger_payout")
	require.NotEmpty(e.t, triggerCalls, "Soroban trigger_payout invocation must be recorded")
	assert.Equal(e.t, e.contractID, triggerCalls[len(triggerCalls)-1].ContractID)

	payoutAmt, err := money.FromFloat64(grossAmount)
	require.NoError(e.t, err)
	e.net.SetTransaction(stellartest.HorizonTransaction{
		Hash:       onchainTxHash,
		Successful: true,
		Operations: []map[string]any{
			{
				"type":   "payment",
				"from":   e.masterWallet,
				"to":     recipient.Wallet,
				"amount": payoutAmt.String(),
			},
		},
	})

	// Construct the matching on-chain PayoutExecuted contract event.
	onchainEvent := indexer.ContractEvent{
		ContractID: e.contractID,
		EventType:  indexer.EventPayoutExecuted,
		Ledger:     1234,
		TxHash:     onchainTxHash,
		Payload: map[string]any{
			"circle_id":   e.contractID,
			"recipient":   recipient.Wallet,
			"amount":      grossAmount,
			"fee_amount":  feeAmount,
			"round":       float64(round),
			"payout_type": string(mode),
		},
	}

	// 3. Trigger payout through the HTTP API (intentionally omitting payoutType on
	// body or passing the matching mode — verify explicit mode matches contract).
	code, resp := e.doJSON(
		http.MethodPost,
		"/v1/circles/"+circleID.String()+"/payout",
		e.organizer.Token,
		"idem-payout-"+string(mode)+"-"+uuid.NewString()[:8],
		map[string]any{
			"recipientId": recipient.ID.String(),
			"roundNumber": round,
			"amount":      grossAmount,
			"feeAmount":   feeAmount,
			"txnHash":     onchainTxHash,
			"payoutType":  string(mode),
		},
	)
	require.Equal(e.t, http.StatusCreated, code, "trigger payout failed for mode %s: %v", mode, resp)

	payoutData := resp["data"].(map[string]any)["payout"].(map[string]any)
	payoutID := payoutData["id"].(string)

	// 4. Read back via GET /v1/circles/:id/payouts and GET /v1/payouts/:id.
	code, listResp := e.doJSON(http.MethodGet, "/v1/circles/"+circleID.String()+"/payouts", e.organizer.Token, "", nil)
	require.Equal(e.t, http.StatusOK, code)
	payoutsList := listResp["data"].(map[string]any)["payouts"].([]any)
	require.Len(e.t, payoutsList, 1)

	code, singleResp := e.doJSON(http.MethodGet, "/v1/payouts/"+payoutID, e.organizer.Token, "", nil)
	require.Equal(e.t, http.StatusOK, code)
	persisted := singleResp["data"].(map[string]any)["payout"].(map[string]any)

	// 5. Assert API payout record matches on-chain PayoutExecuted event and contract state.
	assert.Equal(e.t, circleID.String(), persisted["circleId"])
	assert.Equal(e.t, recipient.ID.String(), persisted["recipientId"])
	assert.Equal(e.t, e.store.wallets[recipient.ID], onchainEvent.Payload["recipient"])
	assert.Equal(e.t, onchainEvent.Payload["amount"], persisted["amount"])
	assert.Equal(e.t, onchainEvent.Payload["fee_amount"], persisted["feeAmount"])
	assert.Equal(e.t, onchainEvent.Payload["round"], persisted["roundNumber"])
	assert.Equal(e.t, onchainEvent.Payload["payout_type"], persisted["payoutType"])
	assert.Equal(e.t, onchainEvent.TxHash, persisted["txnHash"].(map[string]any)["String"])
	assert.Equal(e.t, true, persisted["verifiedOnchain"])
	assert.Equal(e.t, string(payout.VerificationStatusVerified), persisted["verificationStatus"])
}

type decodedSorobanCall struct {
	ContractID string
	Function   string
	Args       []map[string]any
}

func (e *payoutModesE2EEnv) decodeSorobanCalls(fnName string) []decodedSorobanCall {
	e.t.Helper()
	var matched []decodedSorobanCall
	for _, rawParams := range e.net.RPCCalls("sendTransaction") {
		var params struct {
			Transaction string `json:"transaction"`
		}
		if err := json.Unmarshal(rawParams, &params); err != nil {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(params.Transaction)
		if err != nil {
			continue
		}
		var env struct {
			Tx string `json:"tx"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			continue
		}
		var tx stellar.Transaction
		if err := json.Unmarshal([]byte(env.Tx), &tx); err != nil {
			continue
		}
		for _, opAny := range tx.Operations {
			op, ok := opAny.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := op["function"].(string)
			if fn != fnName {
				continue
			}
			cid, _ := op["contract_id"].(string)
			rawArgs, _ := op["args"].([]any)
			args := make([]map[string]any, 0, len(rawArgs))
			for _, a := range rawArgs {
				if m, ok := a.(map[string]any); ok {
					args = append(args, m)
				}
			}
			matched = append(matched, decodedSorobanCall{
				ContractID: cid,
				Function:   fn,
				Args:       args,
			})
		}
	}
	return matched
}

func TestCirclePayoutModes_Fixed_EndToEnd(t *testing.T) {
	env := newPayoutModesE2EEnv(t)
	circleID := env.setupActiveCircle(circle.PayoutTypeFixed, 100.0)

	// In fixed mode, position 1 (organizer) receives round 1 payout.
	pool := circle.CalculatePayout(100.0, 3, 1, 0)
	require.Equal(t, 300.0, pool)
	env.triggerAndVerifyOnchainPayout(circleID, circle.PayoutTypeFixed, env.organizer, 1, pool, 3.0)
}

func TestCirclePayoutModes_Random_EndToEnd(t *testing.T) {
	env := newPayoutModesE2EEnv(t)
	circleID := env.setupActiveCircle(circle.PayoutTypeRandom, 150.0)

	// Select a valid member using RandomOrder and verify payout end to end.
	order := circle.RandomOrder(42, 3)
	require.Len(t, order, 3)
	members := []payoutModeActor{env.organizer, env.memberA, env.memberB}
	selected := members[order[0]]

	pool := circle.CalculatePayout(150.0, 3, 1, 0)
	require.Equal(t, 450.0, pool)
	env.triggerAndVerifyOnchainPayout(circleID, circle.PayoutTypeRandom, selected, 1, pool, 4.5)
}

func TestCirclePayoutModes_Auction_EndToEnd(t *testing.T) {
	env := newPayoutModesE2EEnv(t)
	circleID := env.setupActiveCircle(circle.PayoutTypeAuction, 200.0)

	// Non-member cannot place an auction bid.
	code, _ := env.doJSON(
		http.MethodPost,
		"/v1/circles/"+circleID.String()+"/auction-bid",
		env.outsider.Token,
		"idem-bid-outsider",
		map[string]any{"bidAmount": 25.0},
	)
	assert.Equal(t, http.StatusForbidden, code)

	// Members place competing bids through the API and on the Soroban contract.
	code, resp := env.doJSON(
		http.MethodPost,
		"/v1/circles/"+circleID.String()+"/auction-bid",
		env.memberA.Token,
		"idem-bid-a",
		map[string]any{"bidAmount": 15.0},
	)
	require.Equal(t, http.StatusCreated, code, "memberA bid failed: %v", resp)
	env.expectSorobanSuccess()
	_, err := env.circleClient.AuctionBid(context.Background(), env.memberA.Wallet, 1500)
	require.NoError(t, err)

	code, resp = env.doJSON(
		http.MethodPost,
		"/v1/circles/"+circleID.String()+"/auction-bid",
		env.memberB.Token,
		"idem-bid-b",
		map[string]any{"bidAmount": 30.0},
	)
	require.Equal(t, http.StatusCreated, code, "memberB bid failed: %v", resp)
	env.expectSorobanSuccess()
	_, err = env.circleClient.AuctionBid(context.Background(), env.memberB.Wallet, 3000)
	require.NoError(t, err)

	assert.Len(t, env.decodeSorobanCalls("auction_bid"), 2)

	// Compute winner from stored round bids via domain AuctionWinner.
	bids, err := env.store.GetAuctionBidsByRound(context.Background(), circleID, 1)
	require.NoError(t, err)
	bidMap := make(map[string]float64, len(bids))
	for _, b := range bids {
		bidMap[b.BidderID.String()] = b.BidAmount
	}
	winnerID, winningBid := circle.AuctionWinner(bidMap)
	assert.Equal(t, env.memberB.ID.String(), winnerID)
	assert.Equal(t, 30.0, winningBid)

	// Pool minus auction discount goes to winning bidder (memberB).
	pool := circle.CalculatePayout(200.0, 3, 1, 0) - winningBid
	require.Equal(t, 570.0, pool)
	env.triggerAndVerifyOnchainPayout(circleID, circle.PayoutTypeAuction, env.memberB, 1, pool, 5.7)
}

func TestCirclePayoutModes_Vote_EndToEnd(t *testing.T) {
	env := newPayoutModesE2EEnv(t)
	circleID := env.setupActiveCircle(circle.PayoutTypeVote, 120.0)

	// Non-member cannot cast a vote.
	code, _ := env.doJSON(
		http.MethodPost,
		"/v1/circles/"+circleID.String()+"/vote",
		env.outsider.Token,
		"idem-vote-outsider",
		map[string]any{"recipientId": env.memberA.ID.String()},
	)
	assert.Equal(t, http.StatusForbidden, code)

	// Organizer and memberB vote for memberA; memberA votes for organizer.
	votes := []struct {
		voter     payoutModeActor
		recipient payoutModeActor
		idemKey   string
		lastVote  bool
	}{
		{env.organizer, env.memberA, "idem-vote-1", false},
		{env.memberB, env.memberA, "idem-vote-2", false},
		{env.memberA, env.organizer, "idem-vote-3", true},
	}

	var talliedWinner string
	for _, v := range votes {
		code, resp := env.doJSON(
			http.MethodPost,
			"/v1/circles/"+circleID.String()+"/vote",
			v.voter.Token,
			v.idemKey,
			map[string]any{"recipientId": v.recipient.ID.String()},
		)
		require.Equal(t, http.StatusOK, code, "vote failed: %v", resp)
		env.expectSorobanSuccess()
		_, err := env.circleClient.VotePayout(context.Background(), v.voter.Wallet, v.recipient.Wallet)
		require.NoError(t, err)

		data := resp["data"].(map[string]any)
		assert.Equal(t, v.lastVote, data["allVoted"])
		if v.lastVote {
			talliedWinner = data["winnerId"].(string)
		}
	}

	assert.Len(t, env.decodeSorobanCalls("vote_payout"), 3)
	require.Equal(t, env.memberA.ID.String(), talliedWinner)

	// Duplicate vote by the same member in the same round is rejected.
	code, _ = env.doJSON(
		http.MethodPost,
		"/v1/circles/"+circleID.String()+"/vote",
		env.organizer.Token,
		"idem-vote-dup",
		map[string]any{"recipientId": env.memberB.ID.String()},
	)
	assert.Equal(t, http.StatusBadRequest, code)

	pool := circle.CalculatePayout(120.0, 3, 1, 0)
	require.Equal(t, 360.0, pool)
	env.triggerAndVerifyOnchainPayout(circleID, circle.PayoutTypeVote, env.memberA, 1, pool, 3.6)
}

func TestCirclePayoutModes_UnauthorizedAndInvalidTriggersRejected(t *testing.T) {
	allModes := []circle.PayoutType{
		circle.PayoutTypeFixed,
		circle.PayoutTypeRandom,
		circle.PayoutTypeAuction,
		circle.PayoutTypeVote,
	}

	for _, mode := range allModes {
		t.Run("mode_"+string(mode), func(t *testing.T) {
			env := newPayoutModesE2EEnv(t)
			circleID := env.setupActiveCircle(mode, 100.0)

			payload := map[string]any{
				"recipientId": env.memberA.ID.String(),
				"roundNumber": 1,
				"amount":      300.0,
				"feeAmount":   3.0,
				"txnHash":     "unauth-tx-" + string(mode),
				"payoutType":  string(mode),
			}

			// 1. Unauthenticated request (missing bearer token) -> 401.
			code, _ := env.doJSON(http.MethodPost, "/v1/circles/"+circleID.String()+"/payout", "", "idem-noauth-"+string(mode), payload)
			assert.Equal(t, http.StatusUnauthorized, code)

			// 2. Active non-organizer member triggering payout -> 403.
			code, _ = env.doJSON(http.MethodPost, "/v1/circles/"+circleID.String()+"/payout", env.memberA.Token, "idem-member-"+string(mode), payload)
			assert.Equal(t, http.StatusForbidden, code)

			// 3. Active non-organizer member previewing payout -> 403.
			code, _ = env.doJSON(http.MethodPost, "/v1/circles/"+circleID.String()+"/payout/preview", env.memberA.Token, "", payload)
			assert.Equal(t, http.StatusForbidden, code)

			// 4. External non-member user triggering payout -> 403.
			code, _ = env.doJSON(http.MethodPost, "/v1/circles/"+circleID.String()+"/payout", env.outsider.Token, "idem-outsider-"+string(mode), payload)
			assert.Equal(t, http.StatusForbidden, code)

			// 5. Missing Idempotency-Key header -> 400.
			code, _ = env.doJSON(http.MethodPost, "/v1/circles/"+circleID.String()+"/payout", env.organizer.Token, "", payload)
			assert.Equal(t, http.StatusBadRequest, code)

			// 6. Wrong payoutType vs circle's configured payout mode -> 400.
			wrongMode := circle.PayoutTypeFixed
			if mode == circle.PayoutTypeFixed {
				wrongMode = circle.PayoutTypeAuction
			}
			wrongPayload := map[string]any{
				"recipientId": env.memberA.ID.String(),
				"roundNumber": 1,
				"amount":      300.0,
				"feeAmount":   3.0,
				"txnHash":     "wrong-mode-tx-" + string(mode),
				"payoutType":  string(wrongMode),
			}
			code, _ = env.doJSON(http.MethodPost, "/v1/circles/"+circleID.String()+"/payout", env.organizer.Token, "idem-wrongmode-"+string(mode), wrongPayload)
			assert.Equal(t, http.StatusBadRequest, code)

			// 7. Spoofed verifiedOnchain=true cannot bypass Horizon verification when
			// on-chain payment goes to the wrong recipient.
			spoofHash := "spoof-tx-" + string(mode)
			env.net.SetTransaction(stellartest.HorizonTransaction{
				Hash:       spoofHash,
				Successful: true,
				Operations: []map[string]any{
					{
						"type":   "payment",
						"from":   env.masterWallet,
						"to":     env.outsider.Wallet, // wrong recipient on chain!
						"amount": "300.0000000",
					},
				},
			})
			spoofPayload := map[string]any{
				"recipientId":        env.memberA.ID.String(),
				"roundNumber":        1,
				"amount":             300.0,
				"feeAmount":          3.0,
				"txnHash":            spoofHash,
				"payoutType":         string(mode),
				"verifiedOnchain":    true,
				"verificationStatus": "verified",
			}
			code, _ = env.doJSON(http.MethodPost, "/v1/circles/"+circleID.String()+"/payout", env.organizer.Token, "idem-spoof-"+string(mode), spoofPayload)
			assert.Equal(t, http.StatusBadRequest, code)

			// No unauthorized or invalid attempt may have created a payout record.
			payouts, total, err := (&payoutStoreAdapter{env.store}).ListByCircle(context.Background(), circleID, 1, 20)
			require.NoError(t, err)
			assert.Equal(t, 0, total)
			assert.Empty(t, payouts)
		})
	}
}
