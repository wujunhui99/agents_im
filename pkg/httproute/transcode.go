package routes

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/zeromicro/go-zero/rest/pathvar"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/response"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
)

// maxRequestBody mirrors the go-zero rest default body cap so rpc-transcoded
// routes do not accept larger payloads than the handler routes did.
const maxRequestBody = 1 << 20

// newTranscoder builds the generic HTTP -> gRPC handler for one unary method.
//
// Request mapping: JSON body (object) is merged with query parameters, then path
// parameters override both. Field lookup accepts proto names and JSON names.
// Response mapping: protojson (lowerCamel) wrapped in the gateway's standard
// {code,message,data} envelope, so an rpc route speaks the same HTTP contract as
// handler routes.
func newTranscoder(conn grpc.ClientConnInterface, method protoreflect.MethodDescriptor, emitDefaultValues bool) http.HandlerFunc {
	fullMethod := "/" + string(method.Parent().FullName()) + "/" + string(method.Name())
	input := method.Input()
	output := method.Output()
	marshal := protojson.MarshalOptions{EmitDefaultValues: emitDefaultValues, Resolver: protoregistry.GlobalTypes}
	unmarshal := protojson.UnmarshalOptions{Resolver: protoregistry.GlobalTypes, DiscardUnknown: true}

	return func(w http.ResponseWriter, r *http.Request) {
		request := dynamicpb.NewMessage(input)
		payload, err := mergeRequestPayload(r, input)
		if err != nil {
			writeRouteError(r, w, err)
			return
		}
		if len(payload) > 0 {
			if err := unmarshal.Unmarshal(payload, request); err != nil {
				writeRouteError(r, w, apperror.InvalidArgument(fmt.Sprintf("invalid request: %v", err)))
				return
			}
		}

		reply := dynamicpb.NewMessage(output)
		if err := conn.Invoke(r.Context(), fullMethod, request, reply); err != nil {
			writeRouteError(r, w, rpcerror.FromStatus(err))
			return
		}
		encoded, err := marshal.Marshal(reply)
		if err != nil {
			log.Printf("gateway route: encode %s response: %v", fullMethod, err)
			writeRouteError(r, w, apperror.Internal("internal server error"))
			return
		}
		response.WriteOK(w, json.RawMessage(encoded))
	}
}

// mergeRequestPayload turns body + query + path into one protojson document.
func mergeRequestPayload(r *http.Request, input protoreflect.MessageDescriptor) ([]byte, error) {
	document := make(map[string]any)
	if err := mergeBody(document, r); err != nil {
		return nil, err
	}
	if err := mergeQuery(document, r, input); err != nil {
		return nil, err
	}
	if err := mergePathParams(document, r, input); err != nil {
		return nil, err
	}
	if len(document) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		return nil, apperror.InvalidArgument(fmt.Sprintf("invalid request: %v", err))
	}
	return encoded, nil
}

func mergeBody(document map[string]any, r *http.Request) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBody+1))
	if err != nil {
		return apperror.InvalidArgument(fmt.Sprintf("read request body: %v", err))
	}
	if len(data) > maxRequestBody {
		return apperror.InvalidArgument("request body is too large")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var body map[string]any
	if err := decoder.Decode(&body); err != nil {
		return apperror.InvalidArgument(fmt.Sprintf("invalid JSON body: %v", err))
	}
	if body == nil {
		return apperror.InvalidArgument("request body must be a JSON object")
	}
	for key, value := range body {
		document[key] = value
	}
	return nil
}

func mergeQuery(document map[string]any, r *http.Request, input protoreflect.MessageDescriptor) error {
	query := r.URL.Query()
	for key, values := range query {
		field := fieldForParam(input, key)
		if field == nil {
			// Unknown query parameters (tracking, cache busters) are ignored, matching
			// the existing go-zero form parsing behaviour for handler routes.
			continue
		}
		value, err := paramJSONValue(field, values)
		if err != nil {
			return apperror.InvalidArgument(fmt.Sprintf("invalid query parameter %q: %v", key, err))
		}
		setDocumentField(document, field, value)
	}
	return nil
}

func mergePathParams(document map[string]any, r *http.Request, input protoreflect.MessageDescriptor) error {
	vars := pathvar.Vars(r)
	for name, raw := range vars {
		field := fieldForParam(input, name)
		if field == nil {
			return apperror.Internal(fmt.Sprintf("route path parameter :%s has no request field", name))
		}
		value, err := paramJSONValue(field, []string{raw})
		if err != nil {
			return apperror.InvalidArgument(fmt.Sprintf("invalid path parameter %q: %v", name, err))
		}
		setDocumentField(document, field, value)
	}
	return nil
}

// validatePathParams makes sure every :param in an rpc route can be mapped onto
// the request message; otherwise the route would silently drop a path value.
func validatePathParams(route *Route, input protoreflect.MessageDescriptor) error {
	for _, seg := range route.segments {
		if !seg.param {
			continue
		}
		field := fieldForParam(input, seg.value)
		if field == nil {
			return fmt.Errorf("path parameter :%s has no field on request message %s", seg.value, input.FullName())
		}
		if field.IsMap() {
			return fmt.Errorf("path parameter :%s maps to map field %s, which is not supported", seg.value, field.FullName())
		}
	}
	return nil
}

// setDocumentField writes a parameter under the proto field name and removes the
// same field's JSON-name key, so a body written with lowerCamel and a query using
// snake_case cannot produce duplicate proto fields.
func setDocumentField(document map[string]any, field protoreflect.FieldDescriptor, value any) {
	delete(document, field.JSONName())
	delete(document, string(field.Name()))
	document[string(field.Name())] = value
}

func fieldForParam(message protoreflect.MessageDescriptor, name string) protoreflect.FieldDescriptor {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if field := message.Fields().ByName(protoreflect.Name(name)); field != nil {
		return field
	}
	if field := message.Fields().ByJSONName(name); field != nil {
		return field
	}
	normalized := normalizeParamName(name)
	fields := message.Fields()
	for i := 0; i < fields.Len(); i++ {
		field := fields.Get(i)
		if normalizeParamName(string(field.Name())) == normalized || normalizeParamName(field.JSONName()) == normalized {
			return field
		}
	}
	return nil
}

func normalizeParamName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.ReplaceAll(name, "_", "")
	name = strings.ReplaceAll(name, "-", "")
	return name
}

// paramJSONValue converts raw HTTP strings into JSON values typed for the proto
// field. It returns the value that will be handed to protojson, so scalar kinds
// are converted here instead of relying on protojson's lenient string parsing.
func paramJSONValue(field protoreflect.FieldDescriptor, values []string) (any, error) {
	if field.IsList() {
		items := make([]any, 0, len(values))
		for _, raw := range values {
			for _, piece := range strings.Split(raw, ",") {
				piece = strings.TrimSpace(piece)
				if piece == "" {
					continue
				}
				item, err := scalarJSONValue(field, piece)
				if err != nil {
					return nil, err
				}
				items = append(items, item)
			}
		}
		return items, nil
	}
	if field.IsMap() {
		return nil, fmt.Errorf("map fields are not supported as parameters")
	}
	raw := ""
	if len(values) > 0 {
		raw = strings.TrimSpace(values[0])
	}
	return scalarJSONValue(field, raw)
}

func scalarJSONValue(field protoreflect.FieldDescriptor, raw string) (any, error) {
	switch field.Kind() {
	case protoreflect.StringKind, protoreflect.BytesKind:
		return raw, nil
	case protoreflect.BoolKind:
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("want a boolean, got %q", raw)
		}
		return parsed, nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		if _, err := strconv.ParseInt(raw, 10, 64); err != nil {
			return nil, fmt.Errorf("want an integer, got %q", raw)
		}
		return json.Number(raw), nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind,
		protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		if _, err := strconv.ParseUint(raw, 10, 64); err != nil {
			return nil, fmt.Errorf("want an unsigned integer, got %q", raw)
		}
		return json.Number(raw), nil
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		if _, err := strconv.ParseFloat(raw, 64); err != nil {
			return nil, fmt.Errorf("want a number, got %q", raw)
		}
		return json.Number(raw), nil
	case protoreflect.EnumKind:
		if _, err := strconv.ParseInt(raw, 10, 32); err == nil {
			return json.Number(raw), nil
		}
		return raw, nil
	case protoreflect.MessageKind, protoreflect.GroupKind:
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		var parsed any
		if err := decoder.Decode(&parsed); err != nil {
			return nil, fmt.Errorf("want JSON for a message field, got %q", raw)
		}
		return parsed, nil
	default:
		return nil, fmt.Errorf("unsupported field kind %s", field.Kind())
	}
}
