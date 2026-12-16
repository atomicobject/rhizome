package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

const (
	reqPipeFD  = 3
	respPipeFD = 4
)

type sessionState int

const (
	stateUninitialized sessionState = iota
	stateReady
)

type helperServer struct {
	state  sessionState
	lastID uint64
	store  *s3Store
}

func (h *helperServer) close() {
	if h.store != nil {
		h.store.close()
	}
}

func (h *helperServer) counts() (puts, gets int64) {
	if h.store == nil {
		return 0, 0
	}
	return h.store.counts()
}

func (h *helperServer) handle(ctx context.Context, req requestMeta, payload []byte) (responseMeta, []byte) {
	beforePuts, beforeGets := h.counts()
	resp := responseMeta{
		Version: protocolVersion,
		ID:      req.ID,
	}

	if req.Version != protocolVersion {
		resp.Code = errCodeInvalidInput
		resp.Error = "unsupported protocol version"
		return h.finishResponse(resp, beforePuts, beforeGets), nil
	}
	if req.ID == 0 || req.ID <= h.lastID {
		resp.Code = errCodeInvalidInput
		resp.Error = "request id must strictly increase"
		return h.finishResponse(resp, beforePuts, beforeGets), nil
	}
	h.lastID = req.ID

	opCtx := ctx
	var cancel context.CancelFunc
	if req.TimeoutMS > 0 {
		opCtx, cancel = context.WithTimeout(ctx, time.Duration(req.TimeoutMS)*time.Millisecond)
		defer cancel()
	}

	switch req.Op {
	case opInit:
		if h.state != stateUninitialized {
			resp.Code = errCodeInvalidInput
			resp.Error = "helper is already initialized"
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		if len(payload) > maxCABytes {
			resp.Code = errCodeInvalidInput
			resp.Error = "CA bundle exceeds limit"
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		ep, err := parseLoopbackEndpoint(req.Endpoint)
		if err != nil {
			resp.Code = classifyError(err)
			resp.Error = sanitizeError(err.Error(), req.AccessKeyID, req.SecretAccessKey)
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		region, err := parseRegionName(req.Region)
		if err != nil {
			resp.Code = errCodeInvalidInput
			resp.Error = err.Error()
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		bucket, err := parseBucketName(req.Bucket)
		if err != nil {
			resp.Code = errCodeInvalidInput
			resp.Error = err.Error()
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		store, err := newS3Store(ep, region, bucket, req.AccessKeyID, req.SecretAccessKey, payload)
		if err != nil {
			resp.Code = errCodeInvalidInput
			resp.Error = sanitizeError(err.Error(), req.AccessKeyID, req.SecretAccessKey)
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		if req.CreateBucket {
			if err := store.createBucket(opCtx); err != nil {
				code, msg := store.classifyAndSanitize(err)
				store.close()
				resp.Code = code
				resp.Error = msg
				return h.finishResponse(resp, beforePuts, beforeGets), nil
			}
		}
		h.store = store
		h.state = stateReady
		resp.OK = true
		return h.finishResponse(resp, beforePuts, beforeGets), nil

	case opPut:
		if h.state != stateReady {
			resp.Code = errCodeInvalidInput
			resp.Error = "helper is not initialized"
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		key, err := parseObjectKey(req.Key)
		if err != nil {
			resp.Code = errCodeInvalidInput
			resp.Error = err.Error()
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		if err := h.store.putObject(opCtx, key, payload); err != nil {
			resp.Code, resp.Error = h.store.classifyAndSanitize(err)
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		resp.OK = true
		return h.finishResponse(resp, beforePuts, beforeGets), nil

	case opGet:
		if h.state != stateReady {
			resp.Code = errCodeInvalidInput
			resp.Error = "helper is not initialized"
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		if len(payload) != 0 {
			resp.Code = errCodeInvalidInput
			resp.Error = "get request must not carry a payload"
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		key, err := parseObjectKey(req.Key)
		if err != nil {
			resp.Code = errCodeInvalidInput
			resp.Error = err.Error()
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		data, err := h.store.getObject(opCtx, key)
		if err != nil {
			resp.Code, resp.Error = h.store.classifyAndSanitize(err)
			return h.finishResponse(resp, beforePuts, beforeGets), nil
		}
		resp.OK = true
		return h.finishResponse(resp, beforePuts, beforeGets), data

	default:
		resp.Code = errCodeInvalidInput
		resp.Error = "unknown operation"
		return h.finishResponse(resp, beforePuts, beforeGets), nil
	}
}

func (h *helperServer) finishResponse(resp responseMeta, beforePuts, beforeGets int64) responseMeta {
	afterPuts, afterGets := h.counts()
	resp.ReqPuts = afterPuts - beforePuts
	resp.ReqGets = afterGets - beforeGets
	resp.TotalPuts = afterPuts
	resp.TotalGets = afterGets
	return resp
}

func serve(ctx context.Context, in io.Reader, out io.Writer) error {
	srv := &helperServer{}
	defer srv.close()

	for {
		metaBytes, payload, err := readFrame(in, maxCiphertextBytes)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}

		var req requestMeta
		if err := json.Unmarshal(metaBytes, &req); err != nil {
			return errors.New("decode request metadata failed")
		}

		resp, respPayload := srv.handle(ctx, req, payload)
		respBytes, err := json.Marshal(resp)
		if err != nil {
			return fmt.Errorf("encode response metadata: %w", err)
		}
		if err := writeFrame(out, respBytes, respPayload); err != nil {
			return err
		}
	}
}

func openInheritedPipe(fd uintptr, name string) (*os.File, error) {
	f := os.NewFile(fd, name)
	if f == nil {
		return nil, fmt.Errorf("missing pipe %s", name)
	}
	if _, err := f.Stat(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("invalid pipe %s: %w", name, err)
	}
	return f, nil
}

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "s3helper accepts no command-line arguments")
		os.Exit(2)
	}

	reqFile, err := openInheritedPipe(reqPipeFD, "req")
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(2)
	}
	defer reqFile.Close()

	respFile, err := openInheritedPipe(respPipeFD, "resp")
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(2)
	}
	defer respFile.Close()

	if err := serve(context.Background(), reqFile, respFile); err != nil {
		fmt.Fprintf(os.Stderr, "s3helper stopped: %v\n", err)
		os.Exit(1)
	}
}
