package session_test

import (
	"context"
	"math"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"go.laravel.com/session"
)

func TestSessionReadsAndWritesDotPaths(t *testing.T) {
	s := session.New("", nil)

	s.Put("cart.items", []any{"book"})
	s.Put("locale", nil)

	if got := s.Get("cart.items"); !cmp.Equal(got, []any{"book"}) {
		t.Errorf("Get(cart.items) = %v", got)
	}
	if s.Has("locale") || !s.Exists("locale") {
		t.Error("a nil value should exist but not count as held")
	}
	if got, ok := s.Pull[[]string]("cart.items"); !ok || !cmp.Equal(got, []string{"book"}) || s.Exists("cart.items") {
		t.Errorf("Pull returned %v (%v) and left the key", got, ok)
	}
}

func TestValueConvertsStoredJSONTypes(t *testing.T) {
	// The session keeps the number as a float64.
	s := session.New("", nil)
	s.Put("user_id", 7)
	s.Put("name", "Taylor")

	id, ok := s.Value[int]("user_id")
	if !ok || id != 7 {
		t.Errorf("Value[int] = %v, %v, want 7, true", id, ok)
	}
	if _, ok := s.Value[int]("name"); ok {
		t.Error("Value[int] of a string should report false")
	}
	if _, ok := s.Value[string]("missing"); ok {
		t.Error("Value of a missing key should report false")
	}
}

func TestIntegersPastTwoToTheFiftyThreeKeepEveryDigit(t *testing.T) {
	type tenant struct {
		ID int64 `json:"id"`
	}
	const id = int64(1<<53 + 1)
	stored := session.New("", nil)
	stored.Put("tenant_id", id)
	stored.Put("negative", -id)
	stored.Put("unsigned", uint64(math.MaxUint64))
	stored.Put("tenant", tenant{ID: id})
	stored.Put("count", 7)

	// The values read back the same within the request and after a store
	// saves the session.
	for name, s := range map[string]*session.Session{"put": stored, "loaded": session.New(stored.ID(), stored.Encode())} {
		if got, ok := s.Value[int64]("tenant_id"); !ok || got != id {
			t.Errorf("%s: Value[int64] = %d, %v, want %d", name, got, ok, id)
		}
		if got, ok := s.Value[int64]("negative"); !ok || got != -id {
			t.Errorf("%s: Value[int64] = %d, %v, want %d", name, got, ok, -id)
		}
		if got, ok := s.Value[uint64]("unsigned"); !ok || got != math.MaxUint64 {
			t.Errorf("%s: Value[uint64] = %d, %v, want %d", name, got, ok, uint64(math.MaxUint64))
		}
		if got, ok := s.Value[tenant]("tenant"); !ok || got.ID != id {
			t.Errorf("%s: Value[tenant] = %+v, %v, want ID %d", name, got, ok, id)
		}
		if got := s.Get("tenant_id"); got != id {
			t.Errorf("%s: Get = %#v, want int64 %d", name, got, id)
		}
		if got, ok := s.Value[struct {
			ID any `json:"id"`
		}]("tenant"); !ok || got.ID != id {
			t.Errorf("%s: Value into an any field = %#v, %v, want int64 %d", name, got.ID, ok, id)
		}
		if got := s.Get("count"); got != 7.0 {
			t.Errorf("%s: Get = %#v, want float64 7, as JSON decodes it", name, got)
		}
	}
}

func TestValuesReadFromTheSessionAreCopies(t *testing.T) {
	s := session.New("", nil)
	items := []string{"book"}
	s.Put("cart", map[string]any{"items": items})
	items[0] = "changed after Put"

	var wg sync.WaitGroup
	wg.Go(func() {
		cart, _ := s.Value[map[string]any]("cart")
		cart["coupon"] = "SAVE10"
	})
	wg.Go(func() {
		cart, _ := s.Get("cart").(map[string]any)
		cart["items"] = nil
	})
	wg.Go(func() { s.All() })
	wg.Wait()

	if got := s.Get("cart"); !cmp.Equal(got, map[string]any{"items": []any{"book"}}) {
		t.Errorf("Get(cart) = %v, want the cart as it was put", got)
	}
}

func TestFlashDataLastsOneMoreRequest(t *testing.T) {
	s := session.New("", nil)
	s.Flash("status", "Saved.")
	s.Now("notice", "Shown once.")

	s.AgeFlash() // the request that flashed ends
	if s.Get("status") != "Saved." || s.Exists("notice") {
		t.Fatalf("after one request: status = %v, notice exists = %v", s.Get("status"), s.Exists("notice"))
	}

	s.AgeFlash() // the next request ends
	if s.Exists("status") {
		t.Error("flash data survived a second request")
	}
}

func TestKeepAndReflashExtendFlashData(t *testing.T) {
	s := session.New("", nil)
	s.Flash("status", "Saved.")
	s.Flash("error", "Failed.")
	s.AgeFlash()

	s.Keep("status")
	s.AgeFlash()
	if s.Get("status") != "Saved." || s.Exists("error") {
		t.Fatalf("Keep: status = %v, error exists = %v", s.Get("status"), s.Exists("error"))
	}

	s.Reflash()
	s.AgeFlash()
	if s.Get("status") != "Saved." {
		t.Error("Reflash dropped the flash data")
	}
}

func TestRegenerateChangesTheIDAndTokenAndKeepsData(t *testing.T) {
	s := session.New("", nil)
	s.Put("name", "Taylor")
	old, token := s.ID(), s.Token()

	s.Regenerate()

	if s.ID() == old || !session.ValidID(s.ID()) {
		t.Errorf("ID = %q, want a new valid ID", s.ID())
	}
	if s.Token() == token || len(s.Token()) != 40 {
		t.Errorf("Token = %q, want a new token", s.Token())
	}
	if s.Get("name") != "Taylor" {
		t.Error("Regenerate changed the session's data")
	}
	if diff := cmp.Diff([]string{old}, s.Destroyed()); diff != "" {
		t.Errorf("Destroyed (-want +got):\n%s", diff)
	}

	token = s.Token()
	s.Invalidate()
	if s.Exists("name") || s.Token() == token || len(s.Token()) != 40 {
		t.Error("Invalidate should clear the data and issue a new token")
	}
}

func TestFlushKeepsTheToken(t *testing.T) {
	s := session.New("", nil)
	s.Put("name", "Taylor")
	token := s.Token()

	s.Flush()

	if s.Exists("name") {
		t.Error("Flush kept the session's data")
	}
	if s.Token() != token {
		t.Errorf("Token = %q after Flush, want %q, so open forms still submit", s.Token(), token)
	}
}

func TestNewReplacesAnIDItCouldNotHaveMade(t *testing.T) {
	if s := session.New("../../etc/passwd", nil); !session.ValidID(s.ID()) {
		t.Errorf("ID = %q", s.ID())
	}
}

var stores = map[string]func(t *testing.T) session.Store{
	"memory": func(*testing.T) session.Store { return session.NewMemoryStore(time.Hour) },
	"file":   func(t *testing.T) session.Store { return session.NewFileStore(t.TempDir(), time.Hour) },
}

func TestStoresExpireIdleSessions(t *testing.T) {
	for name, store := range stores {
		t.Run(name, func(t *testing.T) {
			ctx, id, store := context.Background(), session.NewID(), store(t)

			if payload, err := store.Read(ctx, id); payload != nil || err != nil {
				t.Fatalf("Read of a missing session = %q, %v", payload, err)
			}
			if err := store.Write(ctx, id, []byte(`{"a":1}`), session.Write{}); err != nil {
				t.Fatal(err)
			}
			if payload, _ := store.Read(ctx, id); string(payload) != `{"a":1}` {
				t.Fatalf("Read = %q", payload)
			}
			if err := store.Destroy(ctx, id); err != nil {
				t.Fatal(err)
			}
			if payload, _ := store.Read(ctx, id); payload != nil {
				t.Errorf("Read after Destroy = %q", payload)
			}
		})
	}

	// A request that signs the visitor in destroys the old session while
	// the page's other requests may still be reading it.
	t.Run("file destroyed while read", func(t *testing.T) {
		ctx, id, store := context.Background(), session.NewID(), session.NewFileStore(t.TempDir(), time.Hour)

		done := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
					store.Write(ctx, id, []byte("{}"), session.Write{})
					store.Destroy(ctx, id)
				}
			}
		})
		defer wg.Wait()
		defer close(done)

		for range 5000 {
			if _, err := store.Read(ctx, id); err != nil {
				t.Fatalf("Read during Destroy = %v, want the session or nil", err)
			}
		}
	})

	t.Run("memory expiry", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, id, store := context.Background(), session.NewID(), session.NewMemoryStore(time.Hour)
			store.Write(ctx, id, []byte("{}"), session.Write{})

			time.Sleep(time.Hour + time.Second)

			if payload, _ := store.Read(ctx, id); payload != nil {
				t.Errorf("Read of an expired session = %q", payload)
			}
		})
	})
}

// A request that started with the session may save it while another
// request, such as a sign-out, destroys it. Whichever runs first, the
// session stays destroyed.
func TestStoresKeepASessionDestroyedWhileAnotherRequestSavesIt(t *testing.T) {
	for name, store := range stores {
		t.Run(name, func(t *testing.T) {
			ctx, store := context.Background(), store(t)

			for range 2000 {
				id := session.NewID()
				if err := store.Write(ctx, id, []byte("{}"), session.Write{}); err != nil {
					t.Fatal(err)
				}

				var wg sync.WaitGroup
				wg.Go(func() { store.Write(ctx, id, []byte(`{"saved":true}`), session.Write{Existing: true}) })
				wg.Go(func() { store.Destroy(ctx, id) })
				wg.Wait()

				if payload, _ := store.Read(ctx, id); payload != nil {
					t.Fatalf("Read after a save and a destroy that overlapped = %q, want nil", payload)
				}
			}
		})
	}
}

func TestFlashInputScrubsNestedPasswordFieldsWithoutMutatingCaller(t *testing.T) {
	s := session.New("", nil)

	nestedUser := map[string]any{
		"email":                 "taylor@laravel.com",
		"password":              "secret",
		"password_confirmation": "secret",
		"current_password":      "old-secret",
	}
	nestedSlice := []any{
		map[string]any{"name": "Alice", "password": "p1"},
		map[string]any{"name": "Bob", "current_password": "p2"},
	}
	input := map[string]any{
		"password": "top-secret",
		"_form":    "signup",
		"user":     nestedUser,
		"users":    nestedSlice,
		"typed":    map[string]string{"password": "typed-secret", "role": "editor"},
	}

	s.FlashInput(input)

	for _, leaked := range []string{
		"password",
		"_form",
		"user.password",
		"user.password_confirmation",
		"user.current_password",
		"users.0.password",
		"users.1.current_password",
		"typed.password",
	} {
		if val, ok := s.OldInput(leaked); ok {
			t.Errorf("OldInput(%q) leaked %v, want it excluded", leaked, val)
		}
	}

	if got, ok := s.OldInput("user.email"); !ok || got != "taylor@laravel.com" {
		t.Errorf("OldInput(user.email) = %v, %v, want taylor@laravel.com, true", got, ok)
	}
	if got, ok := s.OldInput("users.0.name"); !ok || got != "Alice" {
		t.Errorf("OldInput(users.0.name) = %v, %v, want Alice, true", got, ok)
	}
	if got, ok := s.OldInput("typed.role"); !ok || got != "editor" {
		t.Errorf("OldInput(typed.role) = %v, %v, want editor, true", got, ok)
	}

	// Caller's nested maps and slices must not be mutated in place.
	if nestedUser["password"] != "secret" {
		t.Errorf("caller's nestedUser[password] was mutated to %v", nestedUser["password"])
	}
	if nestedSlice[0].(map[string]any)["password"] != "p1" {
		t.Errorf("caller's nestedSlice[0][password] was mutated")
	}
}
