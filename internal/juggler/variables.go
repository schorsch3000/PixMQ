package juggler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/schorsch3000/PixMQ/internal/scene"
	"github.com/schorsch3000/PixMQ/internal/variable"
)

// Variables are values scene texts show with {{var:name}}. They are set
//
//   - with pixmq/variable/<name>/set (plain payload) or the HTTP API, or
//   - from another topic: pixmq/config/variable/<name> binds the variable
//     to an MQTT topic, optionally with a query into its JSON or YAML.
//
// The current values are kept in pixmq/variable/<name> (retained), so they
// survive restarts.

// variableConfig is pixmq/config/variable/<name>.
type variableConfig struct {
	V      int    `json:"v"`
	Name   string `json:"name,omitempty"`   // what the web interface shows
	Topic  string `json:"topic,omitempty"`  // MQTT topic (wildcards allowed) the value comes from
	Query  string `json:"query,omitempty"`  // path into the payload, e.g. ".temperature"
	Format string `json:"format,omitempty"` // auto (default), json, yaml, text
}

// variableState is pixmq/variable/<name>.
type variableState struct {
	V       int       `json:"v"`
	Value   string    `json:"value"`
	Updated time.Time `json:"updated"`
	Source  string    `json:"source"` // set, http or the bound topic
}

// variableInfo is what the HTTP API shows about a variable.
type variableInfo struct {
	variableState
	Config *variableConfig `json:"config,omitempty"`
	Error  string          `json:"error,omitempty"`   // the last bound message could not be read
	Last   string          `json:"payload,omitempty"` // the last bound message, for trying queries
}

const maxPayloadShown = 4096

var variableName = regexp.MustCompile(`^[A-Za-z0-9_\-]+$`)

func (j *Juggler) subscribeVariables() {
	j.mu.Lock()
	j.boundTopics = map[string]bool{} // a new connection: subscribe again
	j.mu.Unlock()
	for filter, handler := range map[string]func(string, []byte){
		j.topic("variable", "+"):           j.onVariableState,
		j.topic("variable", "+", "set"):    j.onVariableSet,
		j.topic("config", "variable", "+"): j.onVariableConfig,
	} {
		if err := j.broker.Subscribe(filter, handler); err != nil {
			j.log.Error("subscribe", "topic", filter, "err", err)
		}
	}
}

// variable looks up a value for scene.Variables.
func (j *Juggler) variable(name string) (string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	v, ok := j.variables[name]
	return v.Value, ok
}

// onVariableState restores the values a former Juggler kept.
func (j *Juggler) onVariableState(topic string, payload []byte) {
	name := strings.TrimPrefix(topic, j.topic("variable")+"/")
	var s variableState
	if len(payload) == 0 || json.Unmarshal(payload, &s) != nil {
		return
	}
	j.mu.Lock()
	if _, ok := j.variables[name]; !ok {
		j.variables[name] = s
	}
	j.mu.Unlock()
}

func (j *Juggler) onVariableSet(topic string, payload []byte) {
	name := strings.TrimSuffix(strings.TrimPrefix(topic, j.topic("variable")+"/"), "/set")
	j.setVariable(name, strings.TrimSpace(string(payload)), "set")
}

// setVariable changes a value, keeps it and redraws what shows it.
func (j *Juggler) setVariable(name, value, source string) {
	if !variableName.MatchString(name) {
		return
	}
	value = strings.TrimSpace(value)
	if len(value) > 1000 {
		value = value[:1000]
	}
	j.mu.Lock()
	old, existed := j.variables[name]
	s := variableState{V: 1, Value: value, Updated: time.Now().UTC(), Source: source}
	j.variables[name] = s
	j.mu.Unlock()
	if existed && old.Value == value {
		return
	}
	j.broker.Send(j.topic("variable", name), true, mustJSON(s))
	j.kickVariableUsers(name)
}

// kickVariableUsers wakes the screens whose scene shows the variable.
// Live playback renders dynamic items every second anyway; this makes a
// change show at once and starts screens that were waiting for it.
func (j *Juggler) kickVariableUsers(name string) {
	j.mu.Lock()
	var screens []string
	for id, cfg := range j.screens {
		if sc := j.scenes[cfg.Scene]; cfg.Mode != "interactive" && sc != nil && sceneUses(sc, name, j.scenes, nil) {
			screens = append(screens, id)
		}
	}
	j.mu.Unlock()
	for _, s := range screens {
		j.kick(s)
	}
}

func sceneUses(sc *scene.Scene, name string, scenes map[string]*scene.Scene, seen []*scene.Scene) bool {
	if slices.Contains(seen, sc) {
		return false
	}
	seen = append(seen, sc)
	for _, it := range sc.Items {
		if it.Disabled {
			continue
		}
		if it.Type == "scene" && scenes[it.Ref] != nil && sceneUses(scenes[it.Ref], name, scenes, seen) {
			return true
		}
		for _, op := range it.Layers {
			if !op.Disabled && scene.UsesVariable(op.Text, name) {
				return true
			}
		}
	}
	return false
}

func (j *Juggler) onVariableConfig(topic string, payload []byte) {
	name := strings.TrimPrefix(topic, j.topic("config", "variable")+"/")
	j.rememberConfig("variable", name, payload)
	var cfg variableConfig
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &cfg); err != nil {
			j.log.Warn("invalid variable config", "variable", name, "err", err)
			return
		}
	}
	j.mu.Lock()
	if len(payload) == 0 {
		delete(j.variableConfigs, name)
	} else {
		j.variableConfigs[name] = cfg
	}
	subscribe := cfg.Topic != "" && !j.boundTopics[cfg.Topic]
	if subscribe {
		j.boundTopics[cfg.Topic] = true
	}
	j.mu.Unlock()
	if subscribe {
		// Subscribe waits for the broker, which must not happen in a
		// message handler. The subscription stays when the binding goes:
		// the handler only serves the topics configured at that time.
		go func() {
			if err := j.broker.Subscribe(cfg.Topic, j.onBoundTopic); err != nil {
				j.log.Error("subscribe", "topic", cfg.Topic, "err", err)
				j.mu.Lock()
				delete(j.boundTopics, cfg.Topic)
				j.mu.Unlock()
			}
		}()
	}
}

// onBoundTopic sets the variables bound to a topic.
func (j *Juggler) onBoundTopic(topic string, payload []byte) {
	type target struct {
		name string
		cfg  variableConfig
	}
	j.mu.Lock()
	var targets []target
	for name, cfg := range j.variableConfigs {
		if cfg.Topic != "" && topicMatches(cfg.Topic, topic) {
			targets = append(targets, target{name, cfg})
		}
	}
	j.mu.Unlock()
	for _, t := range targets {
		value, err := variable.Extract(payload, t.cfg.Format, t.cfg.Query)
		shown := string(payload)
		if len(shown) > maxPayloadShown {
			shown = shown[:maxPayloadShown]
		}
		j.mu.Lock()
		j.variablePayloads[t.name] = shown
		if err != nil {
			j.variableErrors[t.name] = err.Error()
		} else {
			delete(j.variableErrors, t.name)
		}
		j.mu.Unlock()
		if err != nil {
			j.log.Warn("variable: cannot read the message", "variable", t.name, "topic", topic, "err", err)
			continue
		}
		j.setVariable(t.name, value, topic)
	}
}

// topicMatches tells whether an MQTT topic filter matches a topic.
func topicMatches(filter, topic string) bool {
	f, tp := strings.Split(filter, "/"), strings.Split(topic, "/")
	for i, part := range f {
		if part == "#" {
			return true
		}
		if i >= len(tp) || (part != "+" && part != tp[i]) {
			return false
		}
	}
	return len(f) == len(tp)
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// --- HTTP ---

func (j *Juggler) variableInfoLocked(name string) (variableInfo, bool) {
	s, hasValue := j.variables[name]
	cfg, configured := j.variableConfigs[name]
	if !hasValue && !configured {
		return variableInfo{}, false
	}
	info := variableInfo{variableState: s, Error: j.variableErrors[name], Last: j.variablePayloads[name]}
	if configured {
		info.Config = &cfg
	}
	return info, true
}

func (j *Juggler) httpVariables(w http.ResponseWriter, r *http.Request) {
	j.mu.Lock()
	out := map[string]variableInfo{}
	for name := range j.variables {
		out[name], _ = j.variableInfoLocked(name)
	}
	for name := range j.variableConfigs {
		out[name], _ = j.variableInfoLocked(name)
	}
	j.mu.Unlock()
	httpJSON(w, http.StatusOK, out)
}

func (j *Juggler) httpVariable(w http.ResponseWriter, r *http.Request) {
	j.mu.Lock()
	info, ok := j.variableInfoLocked(r.PathValue("name"))
	j.mu.Unlock()
	if !ok {
		httpError(w, http.StatusNotFound, "no such variable")
		return
	}
	httpJSON(w, http.StatusOK, info)
}

// httpVariableSet sets a value: the body as plain text.
func (j *Juggler) httpVariableSet(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !variableName.MatchString(name) {
		httpError(w, http.StatusBadRequest, "variable names: letters, digits, - and _")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	j.setVariable(name, string(body), "http")
	j.httpVariable(w, r)
}

// httpVariableDelete forgets a value (the binding, if any, stays).
func (j *Juggler) httpVariableDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	j.mu.Lock()
	_, ok := j.variables[name]
	delete(j.variables, name)
	j.mu.Unlock()
	if !ok {
		httpError(w, http.StatusNotFound, "no such variable")
		return
	}
	j.broker.Send(j.topic("variable", name), true, nil)
	j.kickVariableUsers(name)
	w.WriteHeader(http.StatusNoContent)
}

// httpVariableQuery tries a query on a payload: {"payload", "format",
// "query"} -> {"value"} or an error.
func (j *Juggler) httpVariableQuery(w http.ResponseWriter, r *http.Request) {
	var req struct{ Payload, Format, Query string }
	body, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(body, &req)
	}
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	value, err := variable.Extract([]byte(req.Payload), req.Format, req.Query)
	if err != nil {
		httpError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	httpJSON(w, http.StatusOK, map[string]string{"value": value})
}

func checkVariableConfig(body []byte) error {
	var c variableConfig
	if err := json.Unmarshal(body, &c); err != nil {
		return err
	}
	if c.Query != "" && c.Topic == "" {
		return fmt.Errorf("a query needs a topic")
	}
	if _, err := variable.Extract([]byte("{}"), "json", c.Query); err != nil && strings.Contains(err.Error(), "query") {
		return err
	}
	switch c.Format {
	case "", variable.Auto, variable.JSON, variable.YAML, variable.Text:
	default:
		return fmt.Errorf("format: auto, json, yaml or text")
	}
	return nil
}
