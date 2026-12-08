package storemcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
)

// ServeStdio reads newline-delimited JSON-RPC messages and writes one response
// per non-notification request. It stops on EOF or context cancellation.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 16<<20)
	writer := bufio.NewWriter(out)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytesTrimSpace(line)) == 0 {
			continue
		}
		response, err := s.HandleMessage(ctx, line)
		if err != nil {
			return err
		}
		if response == nil {
			continue
		}
		if _, err := writer.Write(response); err != nil {
			return err
		}
		if err := writer.WriteByte('\n'); err != nil {
			return err
		}
		if err := writer.Flush(); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func bytesTrimSpace(input []byte) []byte {
	start, end := 0, len(input)
	for start < end && (input[start] == ' ' || input[start] == '\t' || input[start] == '\r' || input[start] == '\n') {
		start++
	}
	for end > start && (input[end-1] == ' ' || input[end-1] == '\t' || input[end-1] == '\r' || input[end-1] == '\n') {
		end--
	}
	return input[start:end]
}

// MarshalRequest is a small helper for examples and tests.
func MarshalRequest(method string, id any, params any) ([]byte, error) {
	rawID, err := json.Marshal(id)
	if err != nil {
		return nil, err
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return json.Marshal(RPCRequest{JSONRPC: "2.0", ID: rawID, Method: method, Params: rawParams})
}
