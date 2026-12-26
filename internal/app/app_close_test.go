package app

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// closingApp stands in for a running window and returns what closing did to it.
func closingApp() (*App, func() []string) {
	// The give-up timer quits on its own goroutine.
	var mu sync.Mutex
	var events []string
	record := func(event string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event)
	}
	recorded := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(events)
	}
	return &App{emit: record, quit: func() { record("quit") }}, recorded
}

func TestClosingWaitsForTheUI(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, recorded := closingApp()

		for range 2 {
			if ShouldQuit(a) {
				t.Fatal("closed before the UI answered")
			}
			a.HoldClose()
			time.Sleep(time.Hour)
			synctest.Wait()
		}
		if got, want := recorded(), []string{"app:closing", "app:closing"}; !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}

		a.ConfirmClose()
		if !ShouldQuit(a) {
			t.Fatal("stayed open after the UI confirmed")
		}
		if got, want := recorded(), []string{"app:closing", "app:closing", "quit"}; !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
}

func TestClosingAWindowThatDoesNotAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, recorded := closingApp()

		ShouldQuit(a)
		time.Sleep(closeWait - time.Millisecond)
		synctest.Wait()
		ShouldQuit(a)
		time.Sleep(closeWait - time.Millisecond)
		synctest.Wait()
		if slices.Contains(recorded(), "quit") {
			t.Fatal("closed without waiting for the latest request")
		}

		time.Sleep(2 * time.Millisecond)
		synctest.Wait()
		if got, want := recorded(), []string{"app:closing", "app:closing", "quit"}; !slices.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
		if !ShouldQuit(a) {
			t.Fatal("stayed open after giving up on the UI")
		}
	})
}
