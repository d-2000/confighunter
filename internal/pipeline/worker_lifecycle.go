package pipeline

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	ErrShutdownDeadline = errors.New("pipeline: worker shutdown deadline reached")
	ErrLeaseHeartbeat   = errors.New("pipeline: lease heartbeat failed")
)

type permanentJobError struct {
	code string
	err  error
}

func (e *permanentJobError) Error() string { return e.err.Error() }
func (e *permanentJobError) Unwrap() error { return e.err }

func permanentJobFailure(code string, err error) error {
	if err == nil {
		return nil
	}
	return &permanentJobError{code: code, err: err}
}

func classifyJobError(err error) (outcome, code string) {
	if err == nil {
		return "", ""
	}
	if errors.Is(err, ErrShutdownDeadline) {
		return "retryable", "shutdown_timeout"
	}
	if errors.Is(err, ErrLeaseHeartbeat) {
		return "retryable", "lease_heartbeat_failed"
	}
	var permanent *permanentJobError
	if errors.As(err, &permanent) {
		return "permanent", permanent.code
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "retryable", "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "retryable", "cancelled"
	}
	return "retryable", "job_processing_failed"
}

func (w *Worker) runJob(shutdownCtx context.Context, job *Job) (error, bool) {
	jobCtx, cancelJob := context.WithCancel(context.WithoutCancel(shutdownCtx))
	processDone := make(chan error, 1)
	go func() {
		processDone <- w.handle(jobCtx, job)
	}()

	heartbeatInterval := w.heartbeatInterval
	if heartbeatInterval <= 0 {
		heartbeatInterval = 30 * time.Second
	}
	heartbeatErr := make(chan error, 1)
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				heartbeatCtx, cancel := context.WithTimeout(jobCtx, 5*time.Second)
				err := w.queue.RenewLease(heartbeatCtx, job)
				cancel()
				if err != nil {
					if jobCtx.Err() == nil {
						heartbeatErr <- fmt.Errorf("%w: %v", ErrLeaseHeartbeat, err)
						cancelJob()
					}
					return
				}
			}
		}
	}()

	stopHeartbeat := func() {
		cancelJob()
		<-heartbeatDone
	}
	waitAfterCancel := func() (error, bool) {
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case err := <-processDone:
			return err, true
		case <-timer.C:
			return nil, false
		}
	}

	select {
	case err := <-processDone:
		stopHeartbeat()
		return err, true
	case err := <-heartbeatErr:
		cancelJob()
		processErr, stopped := waitAfterCancel()
		<-heartbeatDone
		if !stopped {
			return errors.Join(err, errors.New("pipeline: handler did not stop after lease loss")), false
		}
		return errors.Join(err, processErr), true
	case <-shutdownCtx.Done():
		grace := w.shutdownGrace
		if grace <= 0 {
			grace = 30 * time.Second
		}
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case err := <-processDone:
			stopHeartbeat()
			return err, true
		case err := <-heartbeatErr:
			cancelJob()
			processErr, stopped := waitAfterCancel()
			<-heartbeatDone
			if !stopped {
				return errors.Join(err, errors.New("pipeline: handler did not stop after lease loss")), false
			}
			return errors.Join(err, processErr), true
		case <-timer.C:
			cancelJob()
			processErr, stopped := waitAfterCancel()
			<-heartbeatDone
			if !stopped {
				return errors.Join(ErrShutdownDeadline, errors.New("pipeline: handler did not stop after cancellation")), false
			}
			return errors.Join(ErrShutdownDeadline, processErr), true
		}
	}
}
