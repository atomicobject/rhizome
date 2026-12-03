package indexwriter

import (
	"errors"
	"runtime"
	"time"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
)

func (q *Writer) run() {
	defer close(q.doneCh)
	defer q.cancel()

	ticker := time.NewTicker(q.cfg.PollInterval)
	defer ticker.Stop()
	writeNodeCtx := indexingperf.WithPhase(q.ctx, "total")

	s := newQueueState(q)

	defer func() {
		err := q.Err()
		if err == nil {
			err = q.ctx.Err()
		}
		if err == nil {
			err = errors.New("index write queue stopped before control completed")
		}
		for _, ctrl := range s.pendingCtrls {
			ctrl.complete(err)
		}
	}()

	var handleCommand, handleOther func(raw any) bool

	drainPendingPayloads := func() error {
		s.drainingToCtrl = true
		defer func() { s.drainingToCtrl = false }()
		codePending := len(q.codeCmdCh)
		otherPending := len(q.otherCmdCh)
		for i := 0; i < codePending; i++ {
			if !handleCommand(<-q.codeCmdCh) {
				return q.Err()
			}
		}
		for i := 0; i < otherPending; i++ {
			if !handleOther(<-q.otherCmdCh) {
				return q.Err()
			}
		}
		return nil
	}

	handleCommand = func(raw any) bool { return s.handleCommand(q, raw) }

	// An other-lane payload can depend on code work its submitter sent first
	// (embeddings need their anchors). That send finished before this payload's
	// began, so the work is already buffered: handle it first, or an urgent
	// flush of this payload would overtake it.
	handleOther = func(raw any) bool {
		for range len(q.codeCmdCh) {
			if !handleCommand(<-q.codeCmdCh) {
				return false
			}
		}
		return handleCommand(raw)
	}

	for {
		if err := q.ctx.Err(); err != nil {
			q.fail(err)
			return
		}
		barrierReady := len(s.pendingCtrls) > 0 && q.barrierSettled(s.pendingCtrls[0].barrier())
		s.holdingForCtrl = len(s.pendingCtrls) > 0 && !barrierReady
		if barrierReady {
			ctrl := s.pendingCtrls[0]
			s.pendingCtrls = s.pendingCtrls[1:]
			s.holdingForCtrl = false
			// Record a failure before acknowledging it, so a caller that sees the
			// error cannot submit more work before the writer refuses it.
			if err := drainPendingPayloads(); err != nil {
				q.fail(err)
				ctrl.complete(err)
				return
			}
			err := s.flushAll(q)
			if err == nil {
				err = q.ctx.Err()
			}
			if err == nil {
				err = ctrl.run(q)
			}
			if err != nil {
				q.fail(err)
				ctrl.complete(err)
				return
			}
			ctrl.complete(nil)
			if ctrl.closesWriter() {
				return
			}
			continue
		}

		waitingForInput := len(q.ctrlCh) == 0 && len(q.codeCmdCh) == 0 && len(q.otherCmdCh) == 0 && !s.hasPendingPayloads()
		waitStarted := time.Now()
		if len(q.ctrlCh) > 0 {
			if waitingForInput {
				indexingperf.ObserveLatency(writeNodeCtx, indexingperf.NodeWriteStarved, time.Since(waitStarted))
			}
			if !handleCommand(<-q.ctrlCh) {
				return
			}
			continue
		}
		codeHot := q.cfg.codePriorityActive(time.Now(), s.lastCodeAt, s.codeKind.pending()+len(q.codeCmdCh))
		if codeHot && len(q.codeCmdCh) > 0 {
			if waitingForInput {
				indexingperf.ObserveLatency(writeNodeCtx, indexingperf.NodeWriteStarved, time.Since(waitStarted))
			}
			if !handleCommand(<-q.codeCmdCh) {
				return
			}
			if s.holdingForCtrl {
				runtime.Gosched()
			}
			continue
		}
		if !codeHot && len(q.otherCmdCh) > 0 {
			if waitingForInput {
				indexingperf.ObserveLatency(writeNodeCtx, indexingperf.NodeWriteStarved, time.Since(waitStarted))
			}
			if !handleOther(<-q.otherCmdCh) {
				return
			}
			if s.holdingForCtrl {
				runtime.Gosched()
			}
			continue
		}

		select {
		case <-q.ctx.Done():
			if waitingForInput {
				indexingperf.ObserveLatency(writeNodeCtx, indexingperf.NodeWriteStarved, time.Since(waitStarted))
			}
			if err := q.Err(); err != nil {
				return
			}
			q.fail(q.ctx.Err())
			return
		case raw := <-q.ctrlCh:
			if waitingForInput {
				indexingperf.ObserveLatency(writeNodeCtx, indexingperf.NodeWriteStarved, time.Since(waitStarted))
			}
			if !handleCommand(raw) {
				return
			}
		case raw := <-q.codeCmdCh:
			if waitingForInput {
				indexingperf.ObserveLatency(writeNodeCtx, indexingperf.NodeWriteStarved, time.Since(waitStarted))
			}
			if !handleCommand(raw) {
				return
			}
			if s.holdingForCtrl {
				runtime.Gosched()
			}
		case raw := <-q.otherCmdCh:
			if waitingForInput {
				indexingperf.ObserveLatency(writeNodeCtx, indexingperf.NodeWriteStarved, time.Since(waitStarted))
			}
			if !handleOther(raw) {
				return
			}
			if s.holdingForCtrl {
				runtime.Gosched()
			}
		case <-ticker.C:
			if waitingForInput {
				indexingperf.ObserveLatency(writeNodeCtx, indexingperf.NodeWriteStarved, time.Since(waitStarted))
			}
			if err := s.flushExpired(q, time.Now()); err != nil {
				q.fail(err)
				return
			}
		}
	}
}
