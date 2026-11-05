package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
)

// Accounts for the interface.
//
// These are the manager's own users -- who may open the board and press its buttons
// -- and have nothing to do with the Factorio servers' own players or admins.

// UnmarshallUserJson reads a User out of a request body. This function has side
// effects: it writes to resp and to w in case of an error.
func UnmarshallUserJson(body []byte, w http.ResponseWriter) (user User, resp interface{}, err error) {
	err = json.Unmarshal(body, &user)
	if err != nil {
		resp = fmt.Sprintf("Unable to parse the request body: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusBadRequest)
	}
	return
}

func LoginUser(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	body, resp, err := ReadRequestBody(w, r)
	if err != nil {
		return
	}

	user, resp, err := UnmarshallUserJson(body, w)
	if err != nil {
		return
	}

	log.Printf("Logging in user: %s", user.Username)

	throttleKey := loginThrottleKey(r, user.Username)
	if allowed, wait := loginLimiter.allow(throttleKey); !allowed {
		log.Printf("Login throttled for %s", throttleKey)
		tooManyAttempts(w, wait)
		resp = fmt.Sprintf("too many login attempts, try again in %d seconds", int(wait.Seconds())+1)
		return
	}

	if err = auth.checkPassword(user.Username, user.Password); err != nil {
		loginLimiter.failure(throttleKey)
		resp = fmt.Sprintf("Password for user %s wrong", user.Username)
		log.Println(resp)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	loginLimiter.success(throttleKey)

	session, resp, err := ReadSessionStore(w, r, sessionCookieName)
	if err != nil {
		return
	}

	session.Values["username"] = user.Username

	if resp, err = SaveSession(w, r, session); err != nil {
		return
	}

	log.Printf("User: %s, logged in successfully", user.Username)

	// The account's own record, not the request that authenticated it. The client posts a
	// username and a password, so a user built from that has no role on it -- and every
	// session started out read-only, with the admin pages hidden, until a reload read the
	// stored account back.
	if stored, err := auth.getUser(user.Username); err == nil {
		user = stored
	} else {
		log.Printf("Error reading %s back after login: %s", user.Username, err)
	}

	user.Password = ""
	resp = user
}

func LogoutUser(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	session, resp, err := ReadSessionStore(w, r, sessionCookieName)
	if err != nil {
		return
	}

	delete(session.Values, "username")

	if resp, err = SaveSession(w, r, session); err != nil {
		return
	}

	resp = "User logged out successfully."
}

func GetCurrentLogin(w http.ResponseWriter, r *http.Request) {
	var err error
	var resp interface{}

	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	session, resp, err := ReadSessionStore(w, r, sessionCookieName)
	if err != nil {
		return
	}

	username, ok := session.Values["username"].(string)
	if !ok {
		resp = "not logged in"
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	user, err := auth.getUser(username)
	if err != nil {
		resp = fmt.Sprintf("Error getting user: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	user.Password = ""
	resp = user
}

func ListUsers(w http.ResponseWriter, r *http.Request) {
	var resp interface{}

	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	users, err := auth.listUsers()
	if err != nil {
		resp = fmt.Sprintf("Error listing users: %s", err)
		log.Println(resp)
		return
	}

	for i := range users {
		users[i].Password = ""
	}
	resp = users
}

func AddUser(w http.ResponseWriter, r *http.Request) {
	var resp interface{}

	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	body, resp, err := ReadRequestBody(w, r)
	if err != nil {
		return
	}

	user, resp, err := UnmarshallUserJson(body, w)
	if err != nil {
		return
	}

	err = auth.addUser(user)
	if errors.Is(err, ErrUserExists) {
		resp = fmt.Sprintf("User %s already exists", user.Username)
		log.Println(resp)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err != nil {
		resp = fmt.Sprintf("Error in adding user {%s}: %s", user.Username, err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = fmt.Sprintf("User: %s successfully added.", user.Username)
}

func RemoveUser(w http.ResponseWriter, r *http.Request) {
	var resp interface{}

	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	body, resp, err := ReadRequestBody(w, r)
	if err != nil {
		return
	}

	user, resp, err := UnmarshallUserJson(body, w)
	if err != nil {
		return
	}

	if err := auth.deleteUser(user.Username); err != nil {
		resp = fmt.Sprintf("Error in removing user {%s}, error: %s", user.Username, err)
		log.Println(resp)
		return
	}

	resp = fmt.Sprintf("User: %s successfully removed.", user.Username)
}

func ChangePassword(w http.ResponseWriter, r *http.Request) {
	var resp interface{}

	defer func() { WriteResponse(w, resp) }()

	w.Header().Set("Content-Type", "application/json;charset=UTF-8")

	body, resp, err := ReadRequestBody(w, r)
	if err != nil {
		return
	}

	var user struct {
		OldPassword        string `json:"old_password"`
		NewPassword        string `json:"new_password"`
		NewPasswordConfirm string `json:"new_password_confirmation"`
	}
	if err := json.Unmarshal(body, &user); err != nil {
		resp = fmt.Sprintf("Unable to parse the request body: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// only allow to change its own password: the username comes from the session
	session, resp, err := ReadSessionStore(w, r, sessionCookieName)
	if err != nil {
		return
	}

	username, ok := session.Values["username"].(string)
	if !ok {
		resp = "not logged in"
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	if err := auth.checkPassword(username, user.OldPassword); err != nil {
		resp = fmt.Sprintf("Password for user %s wrong", username)
		log.Println(resp)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	if user.NewPassword != user.NewPasswordConfirm {
		resp = "Password confirmation incorrect"
		log.Println(resp)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	if err := auth.changePassword(username, user.NewPassword); err != nil {
		resp = fmt.Sprintf("Error changing password: %s", err)
		log.Println(resp)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	resp = true
}
