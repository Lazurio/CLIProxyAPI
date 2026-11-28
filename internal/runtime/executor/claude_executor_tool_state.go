package executor

import (
	"net/http"
	"strings"
	"sync"

	"github.com/MoeForge/moego/ojson"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

const claudeOAuthToolAliasStateLimit = 1024

// claudeOAuthToolAliasStoreInitMu guards lazy allocation for executors built
// without a constructor. It lives outside ClaudeExecutor because ForAPIKey
// copies the executor by value, and a mutex field would be copied with it.
var claudeOAuthToolAliasStoreInitMu sync.Mutex

type claudeOAuthToolAliasStore struct {
	mu      sync.Mutex
	entries map[string]claudeOAuthThreadState
	order   []string
}

// Thread betas are immutable upstream, even when a continuation omits the
// tools/thinking/cache fields from which CPA originally derived those betas.
// Keep their wire value alongside the existing bounded, per-message alias state.
type claudeThreadFingerprint struct {
	anthropicBeta string
	callerBetas   string
	operatorBetas string
	credential    string
	upstream      string
}

type claudeOAuthThreadState struct {
	aliases     map[string]string
	fingerprint *claudeThreadFingerprint
}

func (s *claudeOAuthToolAliasStore) load(keys []string) (claudeOAuthThreadState, bool) {
	if s == nil {
		return claudeOAuthThreadState{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		state, ok := s.entries[key]
		if !ok {
			continue
		}
		state.aliases = cloneClaudeOAuthToolAliasMap(state.aliases)
		return state, true
	}
	return claudeOAuthThreadState{}, false
}

func (s *claudeOAuthToolAliasStore) save(keys []string, aliases map[string]string, fingerprint *claudeThreadFingerprint) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]claudeOAuthThreadState)
	}
	for _, key := range keys {
		if key == "" {
			continue
		}
		if _, exists := s.entries[key]; !exists {
			s.order = append(s.order, key)
		}
		s.entries[key] = claudeOAuthThreadState{aliases: cloneClaudeOAuthToolAliasMap(aliases), fingerprint: fingerprint}
	}
	for len(s.order) > claudeOAuthToolAliasStateLimit {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.entries, oldest)
	}
}

func cloneClaudeOAuthToolAliasMap(source map[string]string) map[string]string {
	if len(source) == 0 {
		return map[string]string{}
	}
	clone := make(map[string]string, len(source))
	for key, value := range source {
		clone[key] = value
	}
	return clone
}

func (e *ClaudeExecutor) claudeOAuthToolAliasStore() *claudeOAuthToolAliasStore {
	claudeOAuthToolAliasStoreInitMu.Lock()
	defer claudeOAuthToolAliasStoreInitMu.Unlock()
	if e.oauthToolAliases == nil {
		e.oauthToolAliases = &claudeOAuthToolAliasStore{}
	}
	return e.oauthToolAliases
}

func claudeOAuthToolAliasKeys(payload []byte, messageID string) []string {
	keys := make([]string, 0, 2)
	if previousMessageID := ojson.GetBytesNoCopy(payload, "thread.previous_message_id").String(); previousMessageID != "" {
		keys = append(keys, "message:"+strings.Clone(previousMessageID))
	}
	if messageID != "" {
		keys = append(keys, "message:"+messageID)
	}
	return keys
}

func claudeOAuthToolAliasKeysDoc(doc *ojson.Doc, messageID string) []string {
	keys := make([]string, 0, 2)
	if doc != nil {
		if previousMessageID := doc.Get("thread.previous_message_id").String(); previousMessageID != "" {
			keys = append(keys, "message:"+strings.Clone(previousMessageID))
		}
	}
	if messageID != "" {
		keys = append(keys, "message:"+messageID)
	}
	return keys
}

func claudeThreadContinuationNeedsAliasState(payload []byte) bool {
	if ojson.GetBytesNoCopy(payload, "thread.type").String() != "continue" {
		return false
	}
	previousMessageID := ojson.GetBytesNoCopy(payload, "thread.previous_message_id")
	if !previousMessageID.Exists() || previousMessageID.String() == "" {
		return false
	}
	tools := ojson.GetBytesNoCopy(payload, "tools")
	return !tools.Exists() || !tools.IsArray() || len(tools.Array()) == 0
}

func claudeThreadContinuationNeedsAliasStateDoc(doc *ojson.Doc) bool {
	if doc == nil || doc.Get("thread.type").String() != "continue" {
		return false
	}
	previousMessageID := doc.Get("thread.previous_message_id")
	if !previousMessageID.Exists() || previousMessageID.String() == "" {
		return false
	}
	tools := doc.Get("tools")
	return !tools.Exists() || !tools.IsArray() || len(tools.Array()) == 0
}

func (e *ClaudeExecutor) prepareClaudeOAuthToolNamesForRequest(payload []byte, options claudeMCPAliasOptions) ([]byte, map[string]string, error) {
	if claudeThreadContinuationNeedsAliasState(payload) {
		state, ok := e.claudeOAuthToolAliasStore().load(claudeOAuthToolAliasKeys(payload, ""))
		if !ok {
			return nil, nil, newClaudeThreadNotFoundError()
		}
		return payload, state.aliases, nil
	}
	remapped, aliases := prepareClaudeOAuthToolNamesForUpstream(payload, options)
	return remapped, aliases, nil
}

func (e *ClaudeExecutor) prepareClaudeOAuthToolNamesForRequestDoc(doc *ojson.Doc, options claudeMCPAliasOptions) (map[string]string, error) {
	if claudeThreadContinuationNeedsAliasStateDoc(doc) {
		state, ok := e.claudeOAuthToolAliasStore().load(claudeOAuthToolAliasKeysDoc(doc, ""))
		if !ok {
			return nil, newClaudeThreadNotFoundError()
		}
		return state.aliases, nil
	}
	aliases, _ := prepareClaudeOAuthToolNamesForUpstreamDoc(doc, options)
	return aliases, nil
}

func (e *ClaudeExecutor) rememberClaudeOAuthToolAliases(payload []byte, aliases map[string]string, messageID string, fingerprints ...claudeThreadFingerprint) {
	if ojson.GetBytesNoCopy(payload, "thread.type").String() == "" {
		return
	}
	keys := claudeOAuthToolAliasKeys(payload, messageID)
	if len(keys) == 0 {
		return
	}
	var fingerprint *claudeThreadFingerprint
	if len(fingerprints) > 0 {
		value := fingerprints[0]
		fingerprint = &value
	}
	e.claudeOAuthToolAliasStore().save(keys, aliases, fingerprint)
}

const claudeThreadNotFoundErrorMessage = "No thread state was found for the requested previous_message_id. Replay the full conversation with thread create to start a new Thread."

type claudeThreadNotFoundError struct {
	statusErr
}

func newClaudeThreadNotFoundError() claudeThreadNotFoundError {
	return claudeThreadNotFoundError{statusErr: statusErr{
		code: http.StatusNotFound,
		msg:  claudeThreadNotFoundErrorMessage,
	}}
}

func (claudeThreadNotFoundError) IsRequestScoped() bool { return true }

func (claudeThreadNotFoundError) ResponseBody() []byte {
	return []byte(`{"type":"error","error":{"type":"not_found_error","message":"` + claudeThreadNotFoundErrorMessage + `"}}`)
}

var _ cliproxyexecutor.RequestScopedError = claudeThreadNotFoundError{}
