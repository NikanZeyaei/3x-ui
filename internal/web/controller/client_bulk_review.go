package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

type bulkReviewRequest struct {
	Emails     []string                `json:"emails"`
	Group      string                  `json:"group"`
	ScopeToken string                  `json:"scopeToken"`
	Patch      service.BulkReviewPatch `json:"patch"`
	Token      string                  `json:"token"`
	Until      int64                   `json:"until"`
}

// The signed preview and complete request identify the operation. Retries
// must find it before re-resolving a group the edit itself may have changed.
type reviewJob struct {
	done   chan struct{}
	result service.BulkReviewResult
	err    error
	ended  time.Time
}
type reviewJobStore struct {
	mu   sync.Mutex
	jobs map[[32]byte]*reviewJob
}

var reviewJobs reviewJobStore

func (s *reviewJobStore) start(req bulkReviewRequest, run func() (service.BulkReviewResult, error)) (*reviewJob, error) {
	encoded, err := json.Marshal([]any{database.ConnectionGeneration(), req})
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256(encoded)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jobs == nil {
		s.jobs = make(map[[32]byte]*reviewJob)
	}
	var oldest *reviewJob
	var evict [32]byte
	running := false
	for k, j := range s.jobs {
		if j.ended.IsZero() {
			running = true
			continue
		}
		if time.Since(j.ended) >= 15*time.Minute {
			delete(s.jobs, k)
			continue
		}
		if oldest == nil || j.ended.Before(oldest.ended) {
			oldest, evict = j, k
		}
	}
	if j := s.jobs[key]; j != nil {
		return j, nil
	}
	if running {
		return nil, errors.New("another bulk edit is in progress")
	}
	if len(s.jobs) >= 32 {
		delete(s.jobs, evict)
	}
	j := &reviewJob{done: make(chan struct{}), err: errors.New("bulk edit interrupted")}
	s.jobs[key] = j
	common.GoRecover("bulk-review", func() {
		defer func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			j.ended = time.Now()
			close(j.done)
		}()
		j.result, j.err = run()
	})
	return j, nil
}

func (a *ClientController) bulkReview(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	var req bulkReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		jsonObj(c, nil, err)
		return
	}
	if req.Token == "" {
		scope, err := resolveGroupBulkScope(c, req.Emails, req.Group, req.ScopeToken)
		if err != nil {
			jsonObj(c, nil, err)
			return
		}
		svc := a.clientService.TrackNodeApplies()
		result, _, err := svc.ReviewBulkEdit(&a.inboundService, req.Emails, scope, req.Patch, "", 0)
		jsonObj(c, result, err)
		return
	}
	job, err := reviewJobs.start(req, func() (service.BulkReviewResult, error) {
		var scope *service.GroupBulkScope
		if req.Group != "" || req.ScopeToken != "" {
			if len(req.Emails) != 0 || strings.TrimSpace(req.Group) == "" {
				return service.BulkReviewResult{}, errors.New("use either emails or a group scope")
			}
			var err error
			scope, err = service.ResolveGroupBulkScope(context.Background(), req.Group, req.ScopeToken)
			if err != nil {
				return service.BulkReviewResult{}, err
			}
		}
		svc := a.clientService.TrackNodeApplies()
		result, restart, err := svc.ReviewBulkEdit(&a.inboundService, req.Emails, scope, req.Patch, req.Token, req.Until)
		if restart {
			a.xrayService.SetToNeedRestart()
		}
		if err == nil {
			notifyClientsChanged()
		}
		return result, err
	})
	if err != nil {
		jsonObj(c, nil, err)
		return
	}
	select {
	case <-job.done:
		jsonObj(c, job.result, job.err)
	case <-c.Request.Context().Done():
		return
	case <-time.After(2 * time.Second):
		jsonObj(c, gin.H{"pending": true}, nil)
	}
}
