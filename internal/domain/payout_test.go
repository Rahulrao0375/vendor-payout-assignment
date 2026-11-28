package domain

import (
	"errors"
	"testing"
)

func TestNextStatusTransitionMatrix(t *testing.T) {
	for _, status := range []Status{StatusDraft, StatusApproved, StatusSent, Status("UNKNOWN"), Status("")} {
		for _, action := range []string{"approve", "send", "", "APPROVE", " approve", "send ", "calculate"} {
			t.Run(string(status)+"/"+action, func(t *testing.T) {
				want := Status("")
				if status == StatusDraft && action == "approve" {
					want = StatusApproved
				}
				if status == StatusApproved && action == "send" {
					want = StatusSent
				}
				got, err := NextStatus(status, action)
				if want == "" {
					if !errors.Is(err, ErrInvalidTransition) || got != "" {
						t.Fatalf("got %q, %v; want invalid transition", got, err)
					}
					return
				}
				if err != nil || got != want {
					t.Errorf("got %q, %v; want %q", got, err, want)
				}
			})
		}
	}
}
