package routes

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

type fakeUserServer struct {
	userpb.UnimplementedUserServer

	lastCreate *userpb.CreateUserRequest
	lastByID   *userpb.GetUserByIDRequest
	lastSearch *userpb.SearchAccountsRequest
}

func (s *fakeUserServer) ExistsByIdentifier(_ context.Context, req *userpb.ExistsByIdentifierRequest) (*userpb.ExistsByIdentifierResponse, error) {
	if req.GetIdentifier() == "boom" {
		return nil, status.Error(codes.InvalidArgument, "identifier is invalid")
	}
	return &userpb.ExistsByIdentifierResponse{Identifier: req.GetIdentifier(), Exists: true}, nil
}

func (s *fakeUserServer) GetUserByID(_ context.Context, req *userpb.GetUserByIDRequest) (*userpb.UserResponse, error) {
	s.lastByID = req
	return &userpb.UserResponse{User: &userpb.UserEntity{UserId: req.GetUserId(), Identifier: "alice"}}, nil
}

func (s *fakeUserServer) SearchAccounts(_ context.Context, req *userpb.SearchAccountsRequest) (*userpb.SearchAccountsResponse, error) {
	s.lastSearch = req
	return &userpb.SearchAccountsResponse{Users: []*userpb.UserEntity{{Identifier: req.GetQuery()}}}, nil
}

func (s *fakeUserServer) CreateUser(_ context.Context, req *userpb.CreateUserRequest) (*userpb.UserResponse, error) {
	s.lastCreate = req
	return &userpb.UserResponse{User: &userpb.UserEntity{
		UserId:      "u-new",
		Identifier:  req.GetIdentifier(),
		DisplayName: req.GetDisplayName(),
	}}, nil
}

func startFakeUserGRPC(t *testing.T) (*fakeUserServer, *grpc.ClientConn) {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	fake := &fakeUserServer{}
	server := grpc.NewServer()
	userpb.RegisterUserServer(server, fake)
	go func() {
		_ = server.Serve(listener)
	}()
	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("dial bufconn: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return fake, conn
}

const transcodeTable = `
version: 1
defaults:
  auth: public
  timeout: 5s
  emit_default_values: true
routes:
  - id: exists
    method: GET
    path: /rpc/users/exists
    kind: rpc
    upstream: {service: identity, call: user.v1.User/ExistsByIdentifier}
  - id: by-id
    method: GET
    path: /rpc/users/:user_id
    kind: rpc
    upstream: {service: identity, call: user.v1.User/GetUserByID}
  - id: create
    method: POST
    path: /rpc/users
    kind: rpc
    upstream: {service: identity, call: user.v1.User/CreateUser}
  - id: search
    method: GET
    path: /rpc/accounts/search
    kind: rpc
    upstream: {service: identity, call: user.v1.User/SearchAccounts}
`

func newTranscodeTable(t *testing.T, fake *fakeUserServer, conn *grpc.ClientConn) *Table {
	t.Helper()
	catalog := NewCatalog()
	if err := catalog.Add("identity", conn, "user.v1.User"); err != nil {
		t.Fatalf("catalog: %v", err)
	}
	table, err := buildTableYAML(t, transcodeTable, Options{
		Catalog:  catalog,
		Handlers: testHandlers(),
		Auth:     noAuth(),
	})
	if err != nil {
		t.Fatalf("build table: %v", err)
	}
	return table
}

func decodeEnvelope(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if contentType := recorder.Header().Get("Content-Type"); !strings.Contains(contentType, "application/json") {
		t.Fatalf("content-type=%q", contentType)
	}
	var envelope map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope %q: %v", recorder.Body.String(), err)
	}
	return envelope
}

func TestRPCTranscodeQueryParam(t *testing.T) {
	fake, conn := startFakeUserGRPC(t)
	table := newTranscodeTable(t, fake, conn)

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/rpc/users/exists?identifier=bob", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	envelope := decodeEnvelope(t, recorder)
	if envelope["code"] != "OK" || envelope["message"] != "ok" {
		t.Fatalf("envelope=%v", envelope)
	}
	data, ok := envelope["data"].(map[string]any)
	if !ok {
		t.Fatalf("data=%T", envelope["data"])
	}
	if data["identifier"] != "bob" || data["exists"] != true {
		t.Fatalf("data=%v", data)
	}
}

func TestRPCTranscodePathParam(t *testing.T) {
	fake, conn := startFakeUserGRPC(t)
	table := newTranscodeTable(t, fake, conn)

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/rpc/users/u-42", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if fake.lastByID.GetUserId() != "u-42" {
		t.Fatalf("upstream user_id=%q", fake.lastByID.GetUserId())
	}
	data := decodeEnvelope(t, recorder)["data"].(map[string]any)
	user := data["user"].(map[string]any)
	if user["userId"] != "u-42" {
		t.Fatalf("user=%v", user)
	}
}

func TestRPCTranscodeJSONBody(t *testing.T) {
	fake, conn := startFakeUserGRPC(t)
	table := newTranscodeTable(t, fake, conn)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/rpc/users", strings.NewReader(`{"identifier":"bob","displayName":"Bob","ignoredField":1}`))
	request.Header.Set("Content-Type", "application/json")
	table.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if fake.lastCreate.GetIdentifier() != "bob" {
		t.Fatalf("identifier=%q", fake.lastCreate.GetIdentifier())
	}
	if fake.lastCreate.GetDisplayName() != "Bob" {
		t.Fatalf("displayName=%q (body camelCase should map to display_name)", fake.lastCreate.GetDisplayName())
	}
	data := decodeEnvelope(t, recorder)["data"].(map[string]any)
	user := data["user"].(map[string]any)
	if user["displayName"] != "Bob" {
		t.Fatalf("user=%v", user)
	}
}

func TestRPCTranscodeMapsDownstreamStatusToEnvelope(t *testing.T) {
	fake, conn := startFakeUserGRPC(t)
	table := newTranscodeTable(t, fake, conn)

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/rpc/users/exists?identifier=boom", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	envelope := decodeEnvelope(t, recorder)
	if envelope["code"] != "INVALID_ARGUMENT" || envelope["message"] != "identifier is invalid" {
		t.Fatalf("envelope=%v", envelope)
	}
}

func TestRPCTranscodeTypesQueryValues(t *testing.T) {
	fake, conn := startFakeUserGRPC(t)
	table := newTranscodeTable(t, fake, conn)

	recorder := httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/rpc/accounts/search?query=alice&limit=25", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if fake.lastSearch.GetQuery() != "alice" || fake.lastSearch.GetLimit() != 25 {
		t.Fatalf("upstream request=%+v", fake.lastSearch)
	}

	recorder = httptest.NewRecorder()
	table.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/rpc/accounts/search?query=alice&limit=abc", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	envelope := decodeEnvelope(t, recorder)
	if envelope["code"] != "INVALID_ARGUMENT" {
		t.Fatalf("envelope=%v", envelope)
	}
}
