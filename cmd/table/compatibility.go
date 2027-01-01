package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"preferans.local/server"
)

var serverEngine = server.EngineVersion()

const (
	protocolVersion = "2"
	apiPrefix       = "/v" + protocolVersion + "/"
	appVersion      = "0.1.16"
	previousApp     = "0.1.15"
	friendsVersion  = "1"
	chatVersion     = "1"
	fillVersion     = "1"
	// HTTPS clients negotiate a compatibility identifier. Only room uses
	// the complete package version embedded from engine.rev for compatibility.
	onlineEngine   = "0.1.1"
	defaultRules   = 1
	appHeader      = "X-Vistokrat-App"
	engineHeader   = "X-Vistokrat-Engine"
	protocolHeader = "X-Vistokrat-Protocol"
	rulesHeader    = "X-Vistokrat-Rules"
	updateHeader   = "X-Vistokrat-Update"
	serverHeader   = "X-Vistokrat-Server"
	buildHeader    = "X-Vistokrat-Engine-Build"
	friendsHeader  = "X-Vistokrat-Friends"
	chatHeader     = "X-Vistokrat-Chat"
	fillHeader     = "X-Vistokrat-Fill"
)

func printVersion() {
	fmt.Printf("Vistokrat Server %s  engine %s  protocol %s  rules %d  friends %s  chat %s  fill %s\n",
		server.Version(), serverEngine, protocolVersion, defaultRules, friendsVersion, chatVersion, fillVersion)
}

// The on-wire contract is negotiated on every request, including admissions
// retried after a lost response. Version headers do not authenticate a device.
type clientVersion struct {
	rules  int
	update string
}

func oneHeader(h http.Header, name string) string {
	if v := h.Values(name); len(v) == 1 {
		return v[0]
	}
	return ""
}

// Optional headers are checked whenever present, even on a base operation.
func featureHeader(h http.Header, name, version string, required bool) bool {
	values := h.Values(name)
	if len(values) == 0 {
		return !required
	}
	return len(values) == 1 && values[0] == version
}

func supportsFeatures(r *http.Request, app string) bool {
	path := r.URL.Path
	chat := path == apiPrefix+"messages"
	friends := chat || path == apiPrefix+"friends" || path == apiPrefix+"pulse"
	fill := path == apiPrefix+"fill"
	if (friends || fill) && app != appVersion {
		return false
	}
	return featureHeader(r.Header, friendsHeader, friendsVersion, friends) &&
		featureHeader(r.Header, chatHeader, chatVersion, chat) &&
		featureHeader(r.Header, fillHeader, fillVersion, fill)
}

func negotiate(r *http.Request) (clientVersion, string) {
	app := oneHeader(r.Header, appHeader)
	if strings.HasPrefix(r.URL.Path, "/v1/") || (app != appVersion && app != previousApp) {
		return clientVersion{}, "update_required"
	}
	if oneHeader(r.Header, protocolHeader) != protocolVersion {
		return clientVersion{}, "protocol_mismatch"
	}
	// Only the first edition of Sochi is supported by this server binary.
	if oneHeader(r.Header, rulesHeader) != strconv.Itoa(defaultRules) {
		return clientVersion{}, "rules_mismatch"
	}
	v := clientVersion{rules: defaultRules, update: "current"}
	switch oneHeader(r.Header, engineHeader) {
	case onlineEngine:
	case "0.1.0":
		v.update = "recommended"
	default:
		return clientVersion{}, "engine_incompatible"
	}
	if !supportsFeatures(r, app) {
		return clientVersion{}, "feature_mismatch"
	}
	return v, ""
}

func incompatible(w http.ResponseWriter, reason string) {
	w.Header().Set("Upgrade", "Vistokrat/"+protocolVersion)
	reject(w, http.StatusUpgradeRequired, reason)
}

func (v clientVersion) accept(w http.ResponseWriter, edition int) bool {
	if v.rules != edition {
		incompatible(w, "rules_mismatch")
		return false
	}
	w.Header().Set(protocolHeader, protocolVersion)
	w.Header().Set(rulesHeader, strconv.Itoa(edition))
	w.Header().Set(engineHeader, onlineEngine)
	w.Header().Set(updateHeader, v.update)
	w.Header().Set(serverHeader, server.Version())
	w.Header().Set(buildHeader, serverEngine)
	w.Header().Set(friendsHeader, friendsVersion)
	w.Header().Set(chatHeader, chatVersion)
	w.Header().Set(fillHeader, fillVersion)
	return true
}

// Keep an immutable copy of the complete Rust preset, including the target.
// Normalizing JSON avoids making the order of object keys part of the ABI.
type rulePin struct {
	edition int
	preset  string
}

func normalizedRules(raw json.RawMessage, target int) (string, error) {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil || fields["profile"] != "sochi" ||
		fields["target"] != float64(target) || fields["progress"] == nil || fields["starts"] == nil {
		return "", errors.New("invalid Rust preset")
	}
	preset, err := json.Marshal(fields)
	return string(preset), err
}

func (h *hub) pinRules(target int) (rulePin, error) {
	reply, _, err := h.call(h.newRoomRules, map[string]any{"op": "rules", "target": target})
	if err != nil || reply.Rev != 1 || reply.Engine != serverEngine || reply.Edition != h.newRoomRules {
		return rulePin{}, errors.New("incompatible Rust preset")
	}
	preset, err := normalizedRules(reply.Rules, target)
	if err != nil {
		return rulePin{}, err
	}
	return rulePin{edition: reply.Edition, preset: preset}, nil
}

func setProbeHeaders(h http.Header) {
	h.Set(appHeader, appVersion)
	h.Set(protocolHeader, protocolVersion)
	h.Set(rulesHeader, strconv.Itoa(defaultRules))
	h.Set(engineHeader, onlineEngine)
	h.Set(friendsHeader, friendsVersion)
	h.Set(chatHeader, chatVersion)
	h.Set(fillHeader, fillVersion)
}
