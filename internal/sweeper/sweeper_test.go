package sweeper

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/materializer"
	"github.com/aidenpaleczny/navi/internal/store"
)

type fakeStore struct{ calls, chats, goals int }

func (*fakeStore) Horizon(context.Context) (int, bool, error) { return 0, false, nil }
func (f *fakeStore) PruneLLMCalls(context.Context, time.Time) (int64, error) {
	f.calls++
	return 0, nil
}
func (f *fakeStore) PruneConversations(context.Context, time.Time) (int64, error) {
	f.chats++
	return 0, nil
}
func (*fakeStore) CurrentTZ(context.Context) (string, bool, error) { return "", false, nil }
func (f *fakeStore) EvaluateDueGoals(context.Context, time.Time, *time.Location) (store.GoalEvaluation, error) {
	f.goals++
	return store.GoalEvaluation{}, nil
}

type brokenPlanner struct{}

func (brokenPlanner) All(context.Context) (materializer.Result, error) {
	return materializer.Result{Failed: 1}, errors.New("1 of 9 items failed")
}

func TestOneBrokenItemDoesNotStopTheOtherJobs(t *testing.T) {
	f := &fakeStore{}
	err := New(slog.New(slog.NewTextHandler(io.Discard, nil)), f, brokenPlanner{}, time.UTC).Tick(context.Background())
	if err == nil {
		t.Error("the planning error was swallowed")
	}
	if f.calls != 1 || f.chats != 1 || f.goals != 1 {
		t.Errorf("ran %+v, want each job once", *f)
	}
}
