package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/wujunhui99/agents_im/service/auth/userclient"
)

// fakeUsers implements the two user-rpc surfaces the social login flow needs:
// userclient.User (CreateUser/GetUserByID) and AccountDirectory (typed human
// lookup + SetAccountEmailVerified). Other methods are promoted from the nil
// embedded interface and must not be called by this flow.
type fakeUsers struct {
	userclient.User
	userclient.AccountDirectory

	mu            sync.Mutex
	humans        map[string]*userclient.UserEntity
	agents        map[string]*userclient.UserEntity
	byID          map[string]*userclient.UserEntity
	nextID        int
	createCalls   []*userclient.CreateUserRequest
	verifyCalls   []string
	forceAgent    bool
	createErr     error
	getByIDErr    error
	accountGetErr error
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{
		humans: map[string]*userclient.UserEntity{},
		agents: map[string]*userclient.UserEntity{},
		byID:   map[string]*userclient.UserEntity{},
		nextID: 2000,
	}
}

func (f *fakeUsers) addHuman(email, accountType string, verified bool) *userclient.UserEntity {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	user := &userclient.UserEntity{
		UserId:       fmt.Sprintf("%d", f.nextID),
		PublicUserId: "hum_TESTPUBLICID000000000",
		Email:        email,
		DisplayName:  "Seeded User",
		Name:         "Seeded User",
		AccountType:  accountType,
	}
	f.humans[email] = user
	f.byID[user.GetUserId()] = user
	return user
}

func (f *fakeUsers) addAgent(email string) *userclient.UserEntity {
	f.mu.Lock()
	defer f.mu.Unlock()
	user := &userclient.UserEntity{
		UserId:       "agent-1001",
		PublicUserId: "agt_TESTPUBLICID000000000",
		Email:        email,
		DisplayName:  "Agent",
		AccountType:  "agent",
	}
	f.agents[email] = user
	f.byID[user.GetUserId()] = user
	return user
}

func (f *fakeUsers) CreateUser(_ context.Context, in *userclient.CreateUserRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls = append(f.createCalls, in)
	if f.createErr != nil {
		return nil, f.createErr
	}
	if _, exists := f.humans[in.GetEmail()]; exists {
		return nil, status.Error(codes.AlreadyExists, "human account exists")
	}
	f.nextID++
	user := &userclient.UserEntity{
		UserId:       fmt.Sprintf("%d", f.nextID),
		PublicUserId: "hum_NEWPUBLICID00000000000",
		Email:        in.GetEmail(),
		DisplayName:  in.GetDisplayName(),
		Name:         in.GetName(),
		AccountType:  in.GetAccountType(),
	}
	f.humans[in.GetEmail()] = user
	f.byID[user.GetUserId()] = user
	return &userclient.UserResponse{User: user}, nil
}

func (f *fakeUsers) GetUserByID(_ context.Context, in *userclient.GetUserByIDRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getByIDErr != nil {
		return nil, f.getByIDErr
	}
	user, ok := f.byID[in.GetUserId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return &userclient.UserResponse{User: user}, nil
}

func (f *fakeUsers) GetAccountByEmail(_ context.Context, in *userclient.GetAccountByEmailRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.accountGetErr != nil {
		return nil, f.accountGetErr
	}
	if f.forceAgent {
		if agent, ok := f.agents[in.GetEmail()]; ok {
			return &userclient.UserResponse{User: agent}, nil
		}
	}
	user, ok := f.humans[in.GetEmail()]
	if !ok || in.GetAccountType() != "human" {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return &userclient.UserResponse{User: user}, nil
}

func (f *fakeUsers) ExistsAccountByEmail(_ context.Context, in *userclient.ExistsAccountByEmailRequest, _ ...grpc.CallOption) (*userclient.ExistsAccountByEmailResponse, error) {
	_, human := f.humans[in.GetEmail()]
	_, agent := f.agents[in.GetEmail()]
	exists := human
	if in.GetAccountType() == "agent" {
		exists = agent
	}
	return &userclient.ExistsAccountByEmailResponse{Email: in.GetEmail(), Exists: exists, AccountType: in.GetAccountType()}, nil
}

func (f *fakeUsers) SetAccountEmailVerified(_ context.Context, in *userclient.SetAccountEmailVerifiedRequest, _ ...grpc.CallOption) (*userclient.UserResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verifyCalls = append(f.verifyCalls, in.GetEmail())
	user, ok := f.humans[in.GetEmail()]
	if !ok {
		return nil, status.Error(codes.NotFound, "account not found")
	}
	return &userclient.UserResponse{User: user}, nil
}

type recordingSessions struct {
	mu     sync.Mutex
	active map[string]string
}

func newRecordingSessions() *recordingSessions {
	return &recordingSessions{active: map[string]string{}}
}

func (s *recordingSessions) SetActive(_ context.Context, userID, device, jti string, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active[userID+"|"+device] = jti
	return nil
}

func (s *recordingSessions) Validate(_ context.Context, userID, device, jti string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active[userID+"|"+device] != jti {
		return errors.New("session is not active")
	}
	return nil
}

func decodeErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder) (code, message string) {
	t.Helper()
	var envelope struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v body=%s", err, rec.Body.String())
	}
	return envelope.Code, envelope.Message
}

const socialTestOrigin = "https://agtim.io"

// socialRequest builds a request with an allowed Origin header (or a custom one
// when origin is non-empty; "-" omits Origin/Referer entirely).
func socialRequest(method, target, origin string, body []byte) *http.Request {
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, reader)
	if origin != "-" {
		if origin == "" {
			origin = socialTestOrigin
		}
		req.Header.Set("Origin", origin)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func socialStartRequest(handler http.Handler, provider, returnTo, origin string) *httptest.ResponseRecorder {
	target := "/c/auth/" + provider + "/start"
	if returnTo != "" {
		target += "?return_to=" + url.QueryEscape(returnTo)
	}
	req := socialRequest(http.MethodGet, target, origin, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

type socialStartResult struct {
	state            string
	nonce            string
	challenge        string
	cookie           *http.Cookie
	authorizationURL *url.URL
	expiresAt        time.Time
}

func parseSocialStart(t *testing.T, rec *httptest.ResponseRecorder, cookieName string) socialStartResult {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("start status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("start Cache-Control = %q", got)
	}
	if got := rec.Header().Get("Location"); got != "" {
		t.Fatalf("start must return JSON, not redirect; Location=%q", got)
	}
	var body struct {
		AuthorizationURL string `json:"authorization_url"`
		ExpiresAt        string `json:"expires_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode start body %q: %v", rec.Body.String(), err)
	}
	authURL, err := url.Parse(body.AuthorizationURL)
	if err != nil || !authURL.IsAbs() {
		t.Fatalf("authorization_url = %q: %v", body.AuthorizationURL, err)
	}
	expiresAt, err := time.Parse(time.RFC3339, body.ExpiresAt)
	if err != nil {
		t.Fatalf("expires_at = %q: %v", body.ExpiresAt, err)
	}
	var cookie *http.Cookie
	for _, candidate := range rec.Result().Cookies() {
		if candidate.Name == cookieName {
			cookie = candidate
		}
	}
	if cookie == nil {
		t.Fatalf("start did not set transaction cookie %q", cookieName)
	}
	return socialStartResult{
		state:            authURL.Query().Get("state"),
		nonce:            authURL.Query().Get("nonce"),
		challenge:        authURL.Query().Get("code_challenge"),
		cookie:           cookie,
		authorizationURL: authURL,
		expiresAt:        expiresAt,
	}
}

func socialExchangeRequestForTest(handler http.Handler, provider, code, state, errCode string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	payload := map[string]string{}
	if code != "" {
		payload["code"] = code
	}
	if state != "" {
		payload["state"] = state
	}
	if errCode != "" {
		payload["error"] = errCode
	}
	body, _ := json.Marshal(payload)
	req := socialRequest(http.MethodPost, "/c/auth/"+provider+"/exchange", origin, body)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decodeSocialAuthData(t *testing.T, rec *httptest.ResponseRecorder) *authData {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("exchange status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("exchange Cache-Control = %q", got)
	}
	var envelope struct {
		Code string          `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode exchange body: %v", err)
	}
	var data authData
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		t.Fatalf("decode auth data: %v", err)
	}
	return &data
}

func sessionCookieFromResponse(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == "agents_im_session" && cookie.MaxAge > 0 {
			return cookie
		}
	}
	return nil
}
