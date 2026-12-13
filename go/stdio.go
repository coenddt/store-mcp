package storemcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const maxStdioMessage = 16 << 20

// ServeStdio accepts both MCP stdio Content-Length framed messages and the
// legacy newline-delimited JSON used by early Go hosts. Framed output is chosen
// per request: a framed input receives framed responses, line input keeps NDJSON.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 64*1024)
	writer := bufio.NewWriter(out)
	for {
		raw, framed, err := readStdioMessage(reader)
		if err == io.EOF {
			return writer.Flush()
		}
		if err != nil {
			return err
		}
		if len(raw) == 0 {
			continue
		}
		response, err := s.HandleMessage(ctx, raw)
		if err != nil {
			return err
		}
		if response == nil {
			continue
		}
		if framed {
			if _, err := fmt.Fprintf(writer, "Content-Length: %d\r\n\r\n", len(response)); err != nil {
				return err
			}
		}
		if _, err := writer.Write(response); err != nil {
			return err
		}
		if !framed {
			if err := writer.WriteByte('\n'); err != nil {
				return err
			}
		}
		if err := writer.Flush(); err != nil {
			return err
		}
	}
}

func readStdioMessage(reader *bufio.Reader) ([]byte, bool, error) {
	first, err := reader.Peek(1)
	if err != nil {
		return nil, false, err
	}
	if first[0] == 'C' || first[0] == 'c' {
		return readFramed(reader)
	}
	line, err := reader.ReadBytes('\n')
	if err != nil && !(err == io.EOF && len(line) > 0) {
		return nil, false, err
	}
	return bytesTrimSpace(line), false, nil
}

func readFramed(reader *bufio.Reader) ([]byte, bool, error) {
	length := -1
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, true, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			continue // Transport-specific headers are allowed by LSP framing.
		}
		length, err = strconv.Atoi(strings.TrimSpace(value))
		if err != nil || length < 0 || length > maxStdioMessage {
			return nil, true, fmt.Errorf("stdio: 非法 Content-Length %q", value)
		}
	}
	if length < 0 {
		return nil, true, fmt.Errorf("stdio: 缺少 Content-Length")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, true, err
	}
	return body, true, nil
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
