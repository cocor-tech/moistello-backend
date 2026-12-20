package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/moistello/backend/internal/api/handler"
	"github.com/moistello/backend/internal/domain/governance"
)

type stubGovernanceService struct {
	proposal       *governance.Proposal
	getErr         error
	executeErr     error
	cancelled      bool
	cancelErr      error
	lastGetID      string
	lastCancelID   string
	lastCancelUser string
}

func (s *stubGovernanceService) CreateProposal(context.Context, governance.CreateProposalInput) (*governance.Proposal, error) {
	return nil, nil
}

func (s *stubGovernanceService) ListProposals(context.Context, int, int) ([]governance.Proposal, int, error) {
	return nil, 0, nil
}

func (s *stubGovernanceService) GetProposal(_ context.Context, id string) (*governance.Proposal, error) {
	s.lastGetID = id
	return s.proposal, s.getErr
}

func (s *stubGovernanceService) VoteProposal(context.Context, string, string, bool) error {
	return nil
}

func (s *stubGovernanceService) ExecuteProposal(context.Context, string) error {
	return s.executeErr
}

func (s *stubGovernanceService) CancelProposal(_ context.Context, proposalID, userID string) (bool, error) {
	s.lastCancelID = proposalID
	s.lastCancelUser = userID
	return s.cancelled, s.cancelErr
}

func (s *stubGovernanceService) SetExecutor(governance.ProposalExecutor) {}

// respondTimelock is unexported, so tests drive it through ExecuteProposal,
// which calls it when the service reports the timelock is still active. The
// cases cover both branches: proposal found and proposal lookup failure.
func TestGovernanceHandler_ExecuteProposal_Timelock(t *testing.T) {
	gin.SetMode(gin.TestMode)

	proposalID := uuid.New()
	executableAt := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	passedProposal := &governance.Proposal{
		ID:           proposalID,
		Title:        "Fund the community pool",
		Status:       governance.ProposalStatusPassed,
		ExecutableAt: &executableAt,
	}

	tests := []struct {
		name             string
		proposal         *governance.Proposal
		getErr           error
		wantStatus       int
		wantExecutableAt bool
		wantProposal     bool
	}{
		{
			name:             "timelock active returns 409 with countdown and proposal",
			proposal:         passedProposal,
			wantStatus:       http.StatusConflict,
			wantExecutableAt: true,
			wantProposal:     true,
		},
		{
			name:       "timelock active with lookup failure returns 409 conflict",
			getErr:     errors.New("proposal not found"),
			wantStatus: http.StatusConflict,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubGovernanceService{
				executeErr: governance.ErrTimelockActive,
				proposal:   tc.proposal,
				getErr:     tc.getErr,
			}
			h := handler.NewGovernanceHandler(svc)

			r := gin.New()
			r.POST("/proposals/:id/execute", h.ExecuteProposal)

			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/proposals/"+proposalID.String()+"/execute", nil)
			r.ServeHTTP(w, req)

			require.Equal(t, tc.wantStatus, w.Code)
			assert.Equal(t, proposalID.String(), svc.lastGetID)

			var body map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, false, body["success"])

			if tc.wantExecutableAt {
				assert.Equal(t, governance.ErrTimelockActive.Error(), body["error"])
				assert.Equal(t, executableAt.Format(time.RFC3339), body["executableAt"])
			} else {
				assert.Equal(t, governance.ErrTimelockActive.Error(), body["message"])
			}

			if tc.wantProposal {
				prop, ok := body["proposal"].(map[string]any)
				require.True(t, ok, "response must include the proposal payload")
				assert.Equal(t, proposalID.String(), prop["id"])
				assert.Equal(t, passedProposal.Title, prop["title"])
				assert.Equal(t, string(governance.ProposalStatusPassed), prop["status"])
			} else {
				assert.Nil(t, body["proposal"])
			}
		})
	}
}

func TestGovernanceHandler_CancelProposal(t *testing.T) {
	gin.SetMode(gin.TestMode)

	proposalID := uuid.New()
	userID := uuid.New()
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	passedProposal := &governance.Proposal{
		ID:                proposalID,
		Title:             "Fund the community pool",
		Status:            governance.ProposalStatusPassed,
		CancellationVotes: 1,
		CancelledAt:       &now,
	}

	tests := []struct {
		name          string
		cancelled     bool
		serviceErr    error
		proposal      *governance.Proposal
		getErr        error
		wantStatus    int
		wantCancelled bool
		wantProposal  bool
		wantErrMsg    string
	}{
		{
			name:          "happy path cancels proposal and returns it",
			cancelled:     true,
			proposal:      passedProposal,
			wantStatus:    http.StatusOK,
			wantCancelled: true,
			wantProposal:  true,
		},
		{
			name:          "vote counted below threshold returns cancelled false",
			cancelled:     false,
			proposal:      passedProposal,
			wantStatus:    http.StatusOK,
			wantCancelled: false,
			wantProposal:  true,
		},
		{
			name:          "lookup failure after cancel still returns success",
			cancelled:     true,
			getErr:        errors.New("proposal not found"),
			wantStatus:    http.StatusOK,
			wantCancelled: true,
		},
		{
			name:       "proposal not cancellable returns 409",
			serviceErr: governance.ErrNotCancellable,
			wantStatus: http.StatusConflict,
			wantErrMsg: governance.ErrNotCancellable.Error(),
		},
		{
			name:       "invalid input returns 400",
			serviceErr: errors.New("invalid UUID"),
			wantStatus: http.StatusBadRequest,
			wantErrMsg: "invalid UUID",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubGovernanceService{
				cancelled: tc.cancelled,
				cancelErr: tc.serviceErr,
				proposal:  tc.proposal,
				getErr:    tc.getErr,
			}
			h := handler.NewGovernanceHandler(svc)

			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Set("userID", userID.String())
				c.Next()
			})
			r.POST("/proposals/:id/cancel", h.CancelProposal)

			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/proposals/"+proposalID.String()+"/cancel", nil)
			r.ServeHTTP(w, req)

			require.Equal(t, tc.wantStatus, w.Code)
			assert.Equal(t, proposalID.String(), svc.lastCancelID)
			assert.Equal(t, userID.String(), svc.lastCancelUser)

			if tc.wantStatus == http.StatusOK {
				var resp struct {
					Success bool `json:"success"`
					Data    struct {
						Success   bool `json:"success"`
						Cancelled bool `json:"cancelled"`
						Proposal  *struct {
							ID string `json:"id"`
						} `json:"proposal"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
				assert.True(t, resp.Success)
				assert.True(t, resp.Data.Success)
				assert.Equal(t, tc.wantCancelled, resp.Data.Cancelled)
				if tc.wantProposal {
					require.NotNil(t, resp.Data.Proposal)
					assert.Equal(t, proposalID.String(), resp.Data.Proposal.ID)
				} else {
					assert.Nil(t, resp.Data.Proposal)
				}
			} else {
				var errResp struct {
					Success bool   `json:"success"`
					Message string `json:"message"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &errResp))
				assert.False(t, errResp.Success)
				assert.Equal(t, tc.wantErrMsg, errResp.Message)
			}
		})
	}
}

func TestGovernanceHandler_Health(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name string
		path string
	}{
		{
			name: "happy path returns ok status",
			path: "/governance/health",
		},
		{
			name: "unexpected query parameters keep response stable",
			path: "/governance/health?verbose=true&check=all",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := handler.NewGovernanceHandler(nil)

			r := gin.New()
			r.GET("/governance/health", h.Health)

			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			r.ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)
			assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

			var body map[string]string
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, map[string]string{"status": "ok"}, body)
		})
	}
}
