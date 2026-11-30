package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestVerifyPasswordContextBusyWhenSlotsFull(t *testing.T) {
	hash, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	// Occupy every hashing slot.
	for i := 0; i < cap(argonSlots); i++ {
		argonSlots <- struct{}{}
	}
	release := func() {
		for i := 0; i < cap(argonSlots); i++ {
			<-argonSlots
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := VerifyPasswordContext(ctx, "correct horse", hash); !errors.Is(err, ErrBusy) {
		release()
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	if err := BurnPasswordCheck(ctx, "x"); !errors.Is(err, ErrBusy) {
		release()
		t.Fatalf("burn err = %v, want ErrBusy", err)
	}
	release()

	ok, err := VerifyPasswordContext(context.Background(), "correct horse", hash)
	if err != nil || !ok {
		t.Fatalf("after release: ok=%v err=%v", ok, err)
	}
}

func TestArgonConcurrencyBounds(t *testing.T) {
	if n := cap(argonSlots); n < 2 || n > 4 {
		t.Fatalf("argon slots = %d, want 2..4", n)
	}
}

func TestValidateNewPassword(t *testing.T) {
	for pw, want := range map[string]bool{"": false, "1234567": false, "12345678": true, "ééééééé": false, "éééééééé": true} {
		if got := ValidateNewPassword(pw) == nil; got != want {
			t.Errorf("ValidateNewPassword(%q) ok = %v, want %v", pw, got, want)
		}
	}
}

// The dummy hash must cost the same as a real one, or unknown usernames
// answer faster than known ones.
func TestDummyHashMatchesCurrentCost(t *testing.T) {
	_, key, tc, mem, threads, keyLen, err := parseArgon2id(dummyHash)
	if err != nil {
		t.Fatal(err)
	}
	if tc != argonTime || mem != argonMemory || threads != argonThreads || keyLen != argonKeyLen || len(key) != argonKeyLen {
		t.Fatalf("dummy hash params t=%d m=%d p=%d len=%d differ from HashPassword's", tc, mem, threads, keyLen)
	}
}
