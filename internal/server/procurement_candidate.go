package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"order_processor/internal/store"
)

var errInvalidCandidate = errors.New("请从待确认货源卡片重新选用货源")

func validCandidate(choice store.CandidateSelection) bool {
	return choice.LeaseID > 0 && strings.HasPrefix(choice.Group, "unresolved:") && len(choice.Group) <= 2048 &&
		choice.Key != "" && len(choice.Key) <= 2048
}

func candidateFromQuery(raw string) (*store.CandidateSelection, error) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, errInvalidCandidate
	}
	if !q.Has("candidateGroup") && !q.Has("candidateKey") && !q.Has("leaseId") {
		return nil, nil
	}
	lease, err := strconv.ParseInt(q.Get("leaseId"), 10, 64)
	choice := store.CandidateSelection{Group: q.Get("candidateGroup"), Key: q.Get("candidateKey"), LeaseID: lease}
	if err != nil || len(q["candidateGroup"]) != 1 || len(q["candidateKey"]) != 1 || len(q["leaseId"]) != 1 || !validCandidate(choice) {
		return nil, errInvalidCandidate
	}
	return &choice, nil
}

// Resolve against this user's current shops and demand before consulting a lease.
func findProcurementCandidate(data map[string]any, choice store.CandidateSelection) (group, candidate map[string]any) {
	groups, _ := data["groups"].([]map[string]any)
	for _, group := range groups {
		if group["key"] != choice.Group {
			continue
		}
		candidates, _ := group["sourceCandidates"].([]map[string]any)
		for _, candidate := range candidates {
			if candidate["key"] == choice.Key {
				if candidate["source"] == "1688" && sourceOfferID(candidate) != fmt.Sprint(candidate["sourceItemId"]) {
					return nil, nil
				}
				return group, candidate
			}
		}
		break
	}
	return nil, nil
}

func sendProcurementAccessError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrSupplierBusy) || errors.Is(err, store.ErrSupplierLeaseLost) || errors.Is(err, store.ErrCandidateChanged) {
		send(w, 409, map[string]string{"error": err.Error()})
		return
	}
	send(w, 500, map[string]string{"error": "厂家占用状态读取失败"})
}

func (cache *procurementCache) selectCandidate(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		account := r.PathValue("id")
		if !store.Exists(db, account) {
			send(w, 404, map[string]string{"error": "账户不存在"})
			return
		}
		if !checkWorkspaceShop(w, r, db, account) {
			return
		}
		var choice store.CandidateSelection
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&choice); err != nil || !validCandidate(choice) {
			send(w, 400, map[string]string{"error": errInvalidCandidate.Error()})
			return
		}
		data, err := cache.get(procurementRequestKey(r), false)
		if err != nil {
			send(w, 500, map[string]string{"error": "采购汇总读取失败"})
			return
		}
		_, candidate := findProcurementCandidate(data, choice)
		if candidate == nil {
			send(w, 404, map[string]string{"error": "未找到此项采购需求或候选货源，请刷新采购汇总"})
			return
		}
		source, _ := candidate["source"].(string)
		if err := store.SelectProcurementCandidate(db, account, currentUser(r).ID, choice, source, fmt.Sprint(candidate["sourceItemId"])); err != nil {
			sendProcurementAccessError(w, err)
			return
		}
		send(w, 200, choice)
	}
}
