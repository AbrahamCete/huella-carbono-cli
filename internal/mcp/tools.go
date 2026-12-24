package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/AbrahamCete/huella-carbono-cli/internal/jsonx"
	"github.com/AbrahamCete/huella-carbono-cli/internal/registry"
	"github.com/AbrahamCete/huella-carbono-cli/internal/safe"
)

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type toolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations toolAnnotations `json:"annotations"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallResult struct {
	Content []toolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

func parseObjectNoDuplicateKeys(raw []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("expected JSON object")
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, errors.New("expected string key")
		}
		if _, exists := fields[key]; exists {
			return nil, errors.New("duplicate key")
		}
		if len(fields) >= maxMCPObjectKeys {
			return nil, errors.New("object key limit exceeded")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, err
		}
		fields[key] = val
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return nil, errors.New("unterminated JSON object")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("unexpected trailing tokens")
	}
	return fields, nil
}

func validateMetaObject(raw json.RawMessage) error {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("_meta must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return err
	}
	if v, ok := fields["progressToken"]; ok && !isValidProgressToken(v) {
		return errors.New("_meta.progressToken must be a string or integer")
	}
	return nil
}

func isValidProgressToken(raw json.RawMessage) bool {
	tv := trimJSONWhitespace(raw)
	if len(tv) == 0 {
		return false
	}
	if tv[0] == '"' {
		if jsonx.HasUnpairedSurrogateEscape(tv) {
			return false
		}
		var s string
		return json.Unmarshal(tv, &s) == nil
	}
	if (tv[0] >= '0' && tv[0] <= '9') || tv[0] == '-' {
		_, err := jsonx.ParseExactJSONInt64(tv)
		return err == nil
	}
	return false
}

func validateEmptyObjectParams(raw json.RawMessage) error {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("params must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return err
	}
	for k, v := range fields {
		if k != "_meta" {
			return errors.New("unexpected parameter")
		}
		if err := validateMetaObject(v); err != nil {
			return err
		}
	}
	return nil
}

func validateToolsListParams(raw json.RawMessage) error {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("params must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return err
	}
	for k, v := range fields {
		switch k {
		case "_meta":
			if err := validateMetaObject(v); err != nil {
				return err
			}
		case "cursor":
			s, err := decodeString(v, "cursor")
			if err != nil {
				return errors.New("cursor must be a string")
			}
			if s != "" {
				return errors.New("invalid cursor: tools/list does not support pagination")
			}
		default:
			return errors.New("unexpected parameter")
		}
	}
	return nil
}

func validateClientCapabilities(raw json.RawMessage) error {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("capabilities must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return err
	}
	if rawRoots, ok := fields["roots"]; ok {
		tr := trimJSONWhitespace(rawRoots)
		if len(tr) == 0 || tr[0] != '{' {
			return errors.New("capabilities.roots must be a JSON object")
		}
		rootsFields, err := parseObjectNoDuplicateKeys(tr)
		if err != nil {
			return fmt.Errorf("capabilities.roots: %w", err)
		}
		if rawLC, okLC := rootsFields["listChanged"]; okLC {
			tlc := trimJSONWhitespace(rawLC)
			if !bytes.Equal(tlc, []byte("true")) && !bytes.Equal(tlc, []byte("false")) {
				return errors.New("capabilities.roots.listChanged must be a boolean")
			}
		}
	}
	for _, key := range []string{"sampling", "elicitation", "experimental"} {
		if rawVal, ok := fields[key]; ok {
			tv := trimJSONWhitespace(rawVal)
			if len(tv) == 0 || tv[0] != '{' {
				return fmt.Errorf("capabilities.%s must be a JSON object", key)
			}
		}
	}
	return nil
}

func handleInitialize(id json.RawMessage, version string, rawParams json.RawMessage, hasParams bool) (rpcResponse, bool) {
	if !hasParams {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: params object is required"}}, false
	}
	trimmed := trimJSONWhitespace(rawParams)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: expected JSON object"}}, false
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: " + err.Error()}}, false
	}
	if rawMeta, ok := fields["_meta"]; ok {
		if err := validateMetaObject(rawMeta); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: " + err.Error()}}, false
		}
	}
	rawProto, okProto := fields["protocolVersion"]
	if !okProto {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: protocolVersion must be a non-empty string"}}, false
	}
	protoReq, err := decodeString(rawProto, "protocolVersion")
	if err != nil || strings.TrimSpace(protoReq) == "" {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: protocolVersion must be a non-empty string"}}, false
	}
	rawCaps, okCaps := fields["capabilities"]
	if !okCaps {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: capabilities must be a JSON object"}}, false
	}
	if err := validateClientCapabilities(rawCaps); err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: " + err.Error()}}, false
	}
	rawClient, okClient := fields["clientInfo"]
	trimmedClient := trimJSONWhitespace(rawClient)
	if !okClient || len(trimmedClient) == 0 || trimmedClient[0] != '{' {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo must be a JSON object"}}, false
	}
	clientFields, err := parseObjectNoDuplicateKeys(trimmedClient)
	if err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo: " + err.Error()}}, false
	}
	rn, okN := clientFields["name"]
	if !okN {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo.name must be a non-empty string"}}, false
	}
	clientName, err := decodeString(rn, "clientInfo.name")
	if err != nil || strings.TrimSpace(clientName) == "" {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo.name must be a non-empty string"}}, false
	}
	rv, okV := clientFields["version"]
	if !okV {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo.version must be a non-empty string"}}, false
	}
	clientVer, err := decodeString(rv, "clientInfo.version")
	if err != nil || strings.TrimSpace(clientVer) == "" {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: clientInfo.version must be a non-empty string"}}, false
	}
	proto := defaultProtocolVersion
	if supportedProtocolVersions[protoReq] {
		proto = protoReq
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"protocolVersion": proto,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "huella-carbono-cli", "version": version},
		},
	}, true
}

type props = map[string]any

func objectSchema(required []string, properties props) map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             required,
		"properties":           properties,
	}
}

func stringProp(pattern, description string) props {
	return props{"type": "string", "pattern": pattern, "description": description}
}

func enumProp(values []string, description string) props {
	return props{"type": "string", "enum": values, "description": description}
}

// withPaging adds the shared limit and offset arguments.
func withPaging(p props) props {
	p["limit"] = props{"type": "integer", "minimum": 1, "maximum": registry.MaxLimit, "description": fmt.Sprintf("Rows per page (default %d).", registry.DefaultLimit)}
	p["offset"] = props{"type": "integer", "minimum": 0, "maximum": registry.MaxOffset, "description": "Matching rows to skip (default 0). Pass next_offset from the previous page."}
	return p
}

func yearProp(description string) props {
	return props{"type": "integer", "minimum": registry.MinYear, "maximum": registry.MaxYear, "description": description}
}

func textProp(description string) props {
	return props{"type": "string", "minLength": 1, "maxLength": registry.MaxQueryLength, "description": description}
}

func flagProp(description string) props {
	return props{"type": "boolean", "description": description}
}

func listTools() []toolDefinition {
	ro := toolAnnotations{ReadOnlyHint: true, DestructiveHint: false, IdempotentHint: true, OpenWorldHint: true}
	const caveats = " Read the warnings array. Missing values are null, never 0."
	nif := stringProp(registry.NIFPattern, "Spanish tax ID, such as A78304516.")
	ccaa := textProp("Autonomous community, such as Madrid, Illes Balears, or La Rioja. Accents and word order are ignored.")
	return []toolDefinition{
		{
			Name:        "huella_search_footprints",
			Description: "Search the corporate carbon footprints (tCO2e, scopes 1, 2, and 3) in Spain's official registry (MITECO). Registration covers only some organizations, so this is not an emissions inventory, and the footprints of the last two or three years are still being registered (year_partial)." + caveats,
			InputSchema: objectSchema([]string{}, withPaging(props{
				"query":    textProp("Words of the organization name. Case and accents are ignored."),
				"nif":      nif,
				"year":     yearProp("Year of the footprint, not of the registration."),
				"ccaa":     ccaa,
				"sector":   textProp("CNAE section letter (A to U) or words of its Spanish name, such as hosteleria."),
				"seal":     enumProp(registry.Seals, "The first four values are exact seals. reduzco and compenso match any seal that includes that component."),
				"size":     enumProp(registry.Sizes, "Organization size."),
				"verified": enumProp(registry.YesNo, "Whether a third party verified the footprint."),
			})),
			Annotations: ro,
		},
		{
			Name:        "huella_company_history",
			Description: "Every registered carbon footprint of one organization in Spain, sorted by year. Returns a not_found tool error when the registry has no footprint for the NIF. Use huella_search_footprints to find a NIF by name." + caveats,
			InputSchema: objectSchema([]string{"nif"}, props{"nif": nif}),
			Annotations: ro,
		},
		{
			Name:        "huella_search_projects",
			Description: "Search the CO2 absorption (forest) projects in Spain's official registry: area, expected and available tCO2, promoter, and status. Contact details are never returned." + caveats,
			InputSchema: objectSchema([]string{}, withPaging(props{
				"query":        textProp("Words of the project name, municipality, promoter, or code (such as 2015-b005)."),
				"status":       enumProp(registry.Statuses, "Omit it to search every status."),
				"province":     textProp("Spanish province, such as A Coruna or Rioja, La. Accents and word order are ignored."),
				"ccaa":         ccaa,
				"available":    flagProp("true returns only projects with available absorption units."),
				"transferable": flagProp("true returns only projects that offer units to third parties."),
			})),
			Annotations: ro,
		},
		{
			Name:        "huella_search_offsets",
			Description: "Search the movements of absorption units in Spain's official registry: compensations (offsets), cancellations, transfers, and annulments. totals_by_type covers all matching rows, not only the page." + caveats,
			InputSchema: objectSchema([]string{}, withPaging(props{
				"type":           enumProp(registry.MovementTypes, "Omit it to search every type."),
				"query":          textProp("Words of the organization, recipient, or project name."),
				"nif":            stringProp(registry.NIFPattern, "Spanish tax ID. Only compensations publish it."),
				"project":        stringProp(registry.ProjectCodePattern, "Absorption project code, such as 2015-b005."),
				"year":           yearProp("Year of the movement date."),
				"footprint_year": yearProp("Year of the offset footprint. Only compensations have it."),
			})),
			Annotations: ro,
		},
	}
}

func parseStrictArgs(raw json.RawMessage, allowed map[string]bool) (map[string]json.RawMessage, error) {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	if trimmed[0] != '{' {
		return nil, errors.New("arguments must be a JSON object")
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return nil, err
	}
	for k, v := range fields {
		if !allowed[k] {
			return nil, errors.New("unknown argument")
		}
		if bytes.Equal(trimJSONWhitespace(v), []byte("null")) {
			return nil, fmt.Errorf("argument %q must not be null", k)
		}
	}
	return fields, nil
}

func decodeString(raw json.RawMessage, name string) (string, error) {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '"' {
		return "", fmt.Errorf("argument %q must be a string", name)
	}
	if jsonx.HasUnpairedSurrogateEscape(trimmed) {
		return "", fmt.Errorf("argument %q contains an unpaired UTF-16 surrogate escape", name)
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", fmt.Errorf("argument %q must be a string", name)
	}
	return s, nil
}

func decodeIntegral(raw json.RawMessage, name string, minVal, maxVal int) (int, error) {
	trimmed := trimJSONWhitespace(raw)
	n, err := jsonx.ParseExactJSONInt64(trimmed)
	if err != nil {
		return 0, fmt.Errorf("argument %q must be an integer", name)
	}
	if n < int64(minVal) || n > int64(maxVal) {
		return 0, fmt.Errorf("argument %q must be an integer between %d and %d", name, minVal, maxVal)
	}
	return int(n), nil
}

func invalidParamsError(id json.RawMessage, msg string) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: boundErrorMessage("invalid arguments: " + msg)}}
}

type boundedRawBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedRawBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > b.limit {
		return 0, errFrameTooLarge
	}
	return b.buf.Write(p)
}

// responseTooLarge is the short tool error that replaces an oversized result.
func responseTooLarge(id json.RawMessage, maxBytes int) rpcResponse {
	text := fmt.Sprintf(`{"error":{"code":"response_too_large","message":"response exceeded %d-byte output limit; retry with a smaller limit or a narrower filter"}}`, maxBytes)
	return rpcResponse{JSONRPC: "2.0", ID: id, Result: toolCallResult{Content: []toolContent{{Type: "text", Text: text}}, IsError: true}}
}

// toolJSONResponse encodes tool results as compact JSON inside content[0].text. The encoder
// holds the whole payload in memory before its first write, so the limit here only replaces
// oversized responses. The registry package bounds the text of each result beforehand.
func toolJSONResponse(id json.RawMessage, payload any, isError bool, maxBytes int) rpcResponse {
	if maxBytes <= 0 {
		maxBytes = maxResponseFrameBytes
	}
	bb := &boundedRawBuffer{limit: maxBytes}
	enc := json.NewEncoder(bb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		if errors.Is(err, errFrameTooLarge) {
			return responseTooLarge(id, maxBytes)
		}
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32603, Message: "failed to encode tool response"}}
	}
	text := strings.TrimSuffix(bb.buf.String(), "\n")
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: toolCallResult{
			Content: []toolContent{{Type: "text", Text: text}},
			IsError: isError,
		},
	}
}

func mapDomainError(id json.RawMessage, err error, maxBytes int) rpcResponse {
	var valErr *registry.ValidationError
	if errors.As(err, &valErr) {
		return invalidParamsError(id, valErr.Message)
	}
	var nfErr *registry.NotFoundError
	if errors.As(err, &nfErr) {
		return toolJSONResponse(id, map[string]any{
			"error": map[string]any{
				"code":    "not_found",
				"message": safe.BoundRedacted(nfErr.Message, 512),
			},
		}, true, maxBytes)
	}
	var upErr *registry.UpstreamError
	if errors.As(err, &upErr) {
		code := "upstream_error"
		if upErr.Blocked {
			code = "rate_limited"
		}
		errObj := map[string]any{
			"code":    code,
			"message": safe.BoundRedacted(upErr.Message, 512),
		}
		if upErr.StatusCode > 0 {
			errObj["status_code"] = upErr.StatusCode
		}
		if upErr.RetryAfter != "" {
			errObj["retry_after"] = safe.BoundRedacted(upErr.RetryAfter, 64)
		}
		return toolJSONResponse(id, map[string]any{"error": errObj}, true, maxBytes)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return toolJSONResponse(id, map[string]any{
			"error": map[string]any{
				"code":    "timeout",
				"message": "request timed out",
			},
		}, true, maxBytes)
	}
	return toolJSONResponse(id, map[string]any{
		"error": map[string]any{
			"code":    "internal_error",
			"message": safe.BoundRedacted(err.Error(), 512),
		},
	}, true, maxBytes)
}

func handleToolCall(ctx context.Context, client *registry.Client, id json.RawMessage, rawParams json.RawMessage, maxBytes int) rpcResponse {
	trimmed := trimJSONWhitespace(rawParams)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: expected JSON object"}}
	}
	topFields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: " + err.Error()}}
	}
	var (
		name    string
		rawArgs json.RawMessage
		hasName bool
		hasArgs bool
	)
	for k, v := range topFields {
		switch k {
		case "name":
			s, err := decodeString(v, "name")
			if err != nil || strings.TrimSpace(s) == "" || !utf8.ValidString(s) {
				return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: name must be a non-empty string"}}
			}
			name, hasName = s, true
		case "arguments":
			rawArgs, hasArgs = v, true
		case "_meta":
			if err := validateMetaObject(v); err != nil {
				return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: " + err.Error()}}
			}
		default:
			return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: unexpected parameter"}}
		}
	}
	if !hasName {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: name is required"}}
	}
	if !hasArgs {
		rawArgs = json.RawMessage(`{}`)
	}
	if trimmedArgs := trimJSONWhitespace(rawArgs); len(trimmedArgs) == 0 || trimmedArgs[0] != '{' {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: arguments must be a JSON object"}}
	}
	call, ok := toolHandlers[name]
	if !ok {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params: unknown tool"}}
	}
	res, err := call(ctx, client, rawArgs)
	if err != nil {
		return mapDomainError(id, err, maxBytes)
	}
	return toolJSONResponse(id, res, false, maxBytes)
}

// toolHandlers decode their arguments strictly and then query the client, which validates
// values before any network I/O.
var toolHandlers = map[string]func(context.Context, *registry.Client, json.RawMessage) (any, error){
	"huella_search_footprints": func(ctx context.Context, c *registry.Client, raw json.RawMessage) (any, error) {
		q := registry.FootprintsQuery{Limit: registry.DefaultLimit}
		if err := decodeArgs(raw, arguments{
			"query": &q.Query, "nif": &q.NIF, "year": &q.Year, "ccaa": &q.CCAA, "sector": &q.Sector,
			"seal": &q.Seal, "size": &q.Size, "verified": &q.Verified, "limit": &q.Limit, "offset": &q.Offset,
		}); err != nil {
			return nil, err
		}
		return c.Footprints(ctx, q)
	},
	"huella_company_history": func(ctx context.Context, c *registry.Client, raw json.RawMessage) (any, error) {
		var nif string
		if err := decodeArgs(raw, arguments{"nif": &nif}); err != nil {
			return nil, err
		}
		return c.Company(ctx, nif)
	},
	"huella_search_projects": func(ctx context.Context, c *registry.Client, raw json.RawMessage) (any, error) {
		q := registry.ProjectsQuery{Limit: registry.DefaultLimit}
		if err := decodeArgs(raw, arguments{
			"query": &q.Query, "status": &q.Status, "province": &q.Province, "ccaa": &q.CCAA,
			"available": &q.Available, "transferable": &q.Transferable, "limit": &q.Limit, "offset": &q.Offset,
		}); err != nil {
			return nil, err
		}
		return c.Projects(ctx, q)
	},
	"huella_search_offsets": func(ctx context.Context, c *registry.Client, raw json.RawMessage) (any, error) {
		q := registry.OffsetsQuery{Limit: registry.DefaultLimit}
		if err := decodeArgs(raw, arguments{
			"type": &q.Type, "query": &q.Query, "nif": &q.NIF, "project": &q.Project,
			"year": &q.Year, "footprint_year": &q.FootprintYear, "limit": &q.Limit, "offset": &q.Offset,
		}); err != nil {
			return nil, err
		}
		return c.Offsets(ctx, q)
	},
}

// arguments maps argument names to *string, *int, or *bool destinations.
type arguments map[string]any

// decodeArgs fills the destinations. It rejects unknown, null, empty, and wrongly typed
// values. Absent arguments keep the value of their destination.
func decodeArgs(raw json.RawMessage, dst arguments) error {
	allowed := map[string]bool{}
	for name := range dst {
		allowed[name] = true
	}
	args, err := parseStrictArgs(raw, allowed)
	if err != nil {
		return &registry.ValidationError{Message: err.Error()}
	}
	for name, v := range args {
		switch p := dst[name].(type) {
		case *string:
			*p, err = decodeString(v, name)
			if err == nil && (safe.HasInvalidInput(*p) || safe.IsEffectivelyEmpty(*p)) {
				err = fmt.Errorf("argument %q must be visible text without control or BiDi characters", name)
			}
		case *bool:
			switch string(trimJSONWhitespace(v)) {
			case "true":
				*p = true
			case "false":
				*p = false
			default:
				err = fmt.Errorf("argument %q must be a boolean", name)
			}
		case *int:
			lo, hi := integerRange(name)
			*p, err = decodeIntegral(v, name, lo, hi)
		}
		if err != nil {
			return &registry.ValidationError{Message: err.Error()}
		}
	}
	return nil
}

func integerRange(name string) (lo, hi int) {
	switch name {
	case "limit":
		return 1, registry.MaxLimit
	case "offset":
		return 0, registry.MaxOffset
	}
	return registry.MinYear, registry.MaxYear
}

func parseCancelledNotificationParams(raw json.RawMessage) (string, bool) {
	trimmed := trimJSONWhitespace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return "", false
	}
	fields, err := parseObjectNoDuplicateKeys(trimmed)
	if err != nil {
		return "", false
	}
	var reqIDRaw json.RawMessage
	var hasReqID bool
	for k, v := range fields {
		switch k {
		case "requestId":
			reqIDRaw = v
			hasReqID = true
		case "reason":
			if _, err := decodeString(v, "reason"); err != nil {
				return "", false
			}
		case "_meta":
			if err := validateMetaObject(v); err != nil {
				return "", false
			}
		default:
			return "", false
		}
	}
	if !hasReqID {
		return "", false
	}
	return canonicalRequestID(reqIDRaw)
}
