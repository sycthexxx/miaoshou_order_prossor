package server

import (
	"context"
	"net/http"
	"order_processor/internal/store"
	"time"
)

type desktopReservation struct {
	session string
	user    string
	ready   bool
}

type desktopState struct {
	Occupied bool   `json:"occupied"`
	User     string `json:"user,omitempty"`
}

// Desktop state and subscribers are protected by the account's browser gate.
func (g *browserGate) desktopBusy() bool {
	return g.desktop || g.reservation != nil
}

func (g *browserGate) desktopStateLocked() desktopState {
	state := desktopState{Occupied: g.desktopBusy(), User: g.desktopUser}
	if g.reservation != nil {
		state.User = g.reservation.user
	}
	return state
}

func (g *browserGate) desktopBusyMessage() string {
	if user := g.desktopStateLocked().User; user != "" {
		return user + " 正在使用该账户的远程浏览器，关闭后可打开。"
	}
	return "该账户远程浏览器已被占用，关闭后可打开。"
}

func (g *browserGate) notifyDesktopLocked() {
	for listener := range g.desktopUpdates {
		select {
		case listener <- struct{}{}:
		default:
		}
	}
}

func desktopURL(account string) string {
	return "/desktop/" + account + "/vnc.html?autoconnect=1&resize=scale&path=desktop/" + account + "/websockify"
}

func desktopSessionCookie(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (g *browserGateway) openDesktop(w http.ResponseWriter, r *http.Request) {
	account := r.PathValue("id")
	key := store.StorageKey(g.db, account)
	if key == "" {
		send(w, 404, map[string]string{"error": "账户不存在"})
		return
	}
	gate := g.gate(account)
	if !gate.TryLock() {
		send(w, 409, map[string]string{"error": "账户浏览器正在执行其他操作，请稍后重试"})
		return
	}
	if gate.desktopBusy() {
		message := gate.desktopBusyMessage()
		gate.Unlock()
		send(w, 409, map[string]string{"error": message})
		return
	}
	reservation := &desktopReservation{session: desktopSessionCookie(r), user: currentUser(r).Username}
	gate.reservation = reservation
	gate.notifyDesktopLocked()
	gate.Unlock()

	release := func() {
		gate.Lock()
		defer gate.Unlock()
		if gate.reservation == reservation {
			gate.reservation = nil
			gate.notifyDesktopLocked()
		}
	}
	ready := false
	defer func() {
		if !ready {
			release()
		}
	}()

	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	target, err := g.runtime.Resolve(ctx, key, true)
	if err != nil {
		message, _ := browserRuntimeError(err)
		send(w, 503, map[string]string{"error": message})
		return
	}
	status, data, err := g.call(ctx, target, key, "GET", "status")
	if err != nil || status != 200 || target.Desktop == nil {
		send(w, 503, map[string]string{"error": "远程浏览器暂不可用"})
		return
	}
	job, _ := data["sync"].(map[string]any)
	if job["state"] == "running" {
		send(w, 409, map[string]string{"error": "该账户正在同步订单，请稍后再试"})
		return
	}
	status, data, err = g.call(ctx, target, key, "POST", "login")
	if r.Context().Err() != nil {
		return
	}
	if err != nil || status != 200 || data["state"] == "closed" {
		send(w, 503, map[string]string{"error": "远程浏览器启动失败，请稍后重试"})
		return
	}
	gate.Lock()
	reservation.ready = true
	gate.Unlock()
	ready = true
	// Release if the new tab is closed or never completes the noVNC handshake.
	time.AfterFunc(30*time.Second, release)
	send(w, 200, map[string]string{"desktopURL": desktopURL(account)})
}

func (g *browserGateway) desktopStream(auth *authentication) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		gate := g.gate(r.PathValue("id"))
		updates := make(chan struct{}, 1)
		gate.Lock()
		if gate.desktopUpdates == nil {
			gate.desktopUpdates = make(map[chan struct{}]struct{})
		}
		gate.desktopUpdates[updates] = struct{}{}
		updates <- struct{}{}
		gate.Unlock()
		defer func() {
			gate.Lock()
			delete(gate.desktopUpdates, updates)
			gate.Unlock()
		}()
		serveAccountStream(w, r, auth, updates, func(_ struct{}, write func(any) error) error {
			gate.Lock()
			state := gate.desktopStateLocked()
			gate.Unlock()
			return write(state)
		})
	}
}

func monitorDesktopSession(r *http.Request, auth *authentication, account string, cancel context.CancelFunc) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			user, ok := auth.user(r)
			if !ok || (!user.IsAdmin && !auth.allowed(r, r.Pattern, account, user)) || !store.Exists(auth.db, account) {
				cancel()
				return
			}
		}
	}
}
