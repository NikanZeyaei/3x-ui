package controller

import (
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

func TestBulkReviewRetainsResultsOnRetry(t *testing.T) {
	var store reviewJobStore
	req := bulkReviewRequest{Token: "signed", Emails: []string{"alex"}, Patch: service.BulkReviewPatch{AddDays: 7}}
	finish := make(chan struct{})
	job, err := store.start(req, func() (service.BulkReviewResult, error) {
		<-finish
		return service.BulkReviewResult{Rows: []service.BulkReviewRow{{Email: "alex", Status: "applied"}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	retry, err := store.start(req, nil)
	changed := req
	changed.Patch.AddDays = 8
	_, conflict := store.start(changed, nil)
	close(finish)
	if err != nil || retry != job || conflict == nil {
		t.Fatal("invalid request deduplication", err, conflict)
	}
	select {
	case <-job.done:
	case <-time.After(5 * time.Second):
		t.Fatal("job stalled")
	}
	cached, err := store.start(req, nil)
	if err != nil || cached != job || cached.err != nil || len(cached.result.Rows) != 1 || cached.result.Rows[0].Status != "applied" {
		t.Fatal("missing stored outcome", err)
	}
}
