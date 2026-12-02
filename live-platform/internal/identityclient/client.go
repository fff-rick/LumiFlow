package identityclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/example/live-platform/internal/auth"
	"github.com/example/live-platform/internal/identityprojection"
	"github.com/example/live-platform/internal/room"
)

type Client struct {
	identityBase  string
	roomBase      string
	internalToken string
	http          *http.Client
}

type statusError struct {
	code int
}

func (e statusError) Error() string { return fmt.Sprintf("upstream status=%d", e.code) }

func NewInternal(base, token string) *Client {
	return NewSplit(base, base, token)
}

func NewSplit(identityBase, roomBase, token string) *Client {
	return &Client{
		identityBase: strings.TrimRight(identityBase, "/"), roomBase: strings.TrimRight(roomBase, "/"),
		internalToken: token, http: &http.Client{Timeout: 800 * time.Millisecond},
	}
}

func (c *Client) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.identityBase+"/health", nil)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("identity health: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("identity health status=%d", res.StatusCode)
	}
	return nil
}

func (c *Client) call(ctx context.Context, base, method, path string, out any) (err error) {
	r, err := http.NewRequestWithContext(ctx, method, base+path, nil)
	if err != nil {
		return err
	}
	if c.internalToken != "" {
		r.Header.Set("X-Internal-Token", c.internalToken)
	}
	res, err := c.http.Do(r)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := res.Body.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("close identity-room response body: %w", closeErr)
		}
	}()
	if res.StatusCode/100 != 2 {
		return statusError{code: res.StatusCode}
	}
	return json.NewDecoder(res.Body).Decode(out)
}
func (c *Client) SyncFluxFeed(ctx context.Context, projection identityprojection.Projection) error {
	body, err := json.Marshal(struct {
		ID        int64  `json:"id"`
		Account   string `json:"account"`
		Nickname  string `json:"nickname"`
		AvatarURL string `json:"avatar_url"`
		Enabled   bool   `json:"enabled"`
	}{projection.ID, projection.Account, projection.Nickname, projection.AvatarURL, projection.Enabled})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.identityBase+"/internal/v1/users/fluxfeed-sync", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Token", c.internalToken)
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("identity status=%d", res.StatusCode)
	}
	return nil
}
func (c *Client) Get(ctx context.Context, id int64) (room.Room, error) {
	var v room.Room
	e := c.call(ctx, c.roomBase, "GET", fmt.Sprintf("/internal/v1/rooms/%d", id), &v)
	return v, e
}
func (c *Client) GetRoomAccess(ctx context.Context, r, u int64) (room.RoomAccess, error) {
	var v room.RoomAccess
	e := c.call(ctx, c.roomBase, "GET", fmt.Sprintf("/internal/v1/rooms/%d/access/%d", r, u), &v)
	return v, e
}
func (c *Client) IsBanned(ctx context.Context, r, u int64) (bool, error) {
	v, e := c.GetRoomAccess(ctx, r, u)
	return v.Banned, e
}
func (c *Client) IsMuted(ctx context.Context, r, u int64) (bool, error) {
	v, e := c.GetRoomAccess(ctx, r, u)
	return v.Muted, e
}
func (c *Client) Join(ctx context.Context, r, u int64) (room.Room, error) {
	var v room.Room
	e := c.call(ctx, c.roomBase, "POST", fmt.Sprintf("/internal/v1/rooms/%d/join/%d", r, u), &v)
	return v, e
}
func (c *Client) User(ctx context.Context, id int64) (auth.User, error) {
	var v struct {
		ID        int64     `json:"id"`
		Account   string    `json:"account"`
		Username  string    `json:"username"`
		Nickname  string    `json:"nickname"`
		Avatar    string    `json:"avatar"`
		Status    int       `json:"status"`
		CreatedAt time.Time `json:"created_at"`
	}
	e := c.call(ctx, c.identityBase, "GET", fmt.Sprintf("/internal/v1/users/%d", id), &v)
	var status statusError
	if errors.As(e, &status) && status.code == http.StatusNotFound {
		e = auth.ErrUserNotFound
	}
	return auth.User{ID: v.ID, Account: v.Account, Username: v.Username, Nickname: v.Nickname, Avatar: v.Avatar, Status: v.Status, CreatedAt: v.CreatedAt}, e
}

func (c *Client) Nickname(ctx context.Context, id int64) (string, bool, error) {
	u, err := c.User(ctx, id)
	if errors.Is(err, auth.ErrUserNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return u.Nickname, true, nil
}
func (c *Client) Create(context.Context, int64, string) (room.Room, error) {
	return room.Room{}, fmt.Errorf("unsupported")
}
func (c *Client) List(context.Context, room.Status, int) ([]room.Room, error) {
	return nil, fmt.Errorf("unsupported")
}
func (c *Client) Start(context.Context, int64, int64) (room.Room, error) {
	return room.Room{}, fmt.Errorf("unsupported")
}
func (c *Client) Stop(context.Context, int64, int64) (room.Room, error) {
	return room.Room{}, fmt.Errorf("unsupported")
}
func (c *Client) Mute(context.Context, int64, int64, int64, time.Duration, string) error {
	return fmt.Errorf("unsupported")
}
func (c *Client) Unmute(context.Context, int64, int64, int64) error { return fmt.Errorf("unsupported") }
func (c *Client) ListMutes(context.Context, int64, int64) ([]room.Mute, error) {
	return nil, fmt.Errorf("unsupported")
}
func (c *Client) Ban(context.Context, int64, int64, int64, string) error {
	return fmt.Errorf("unsupported")
}
func (c *Client) Unban(context.Context, int64, int64, int64) error { return fmt.Errorf("unsupported") }
func (c *Client) ListBans(context.Context, int64, int64) ([]room.Ban, error) {
	return nil, fmt.Errorf("unsupported")
}
