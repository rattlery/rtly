// Package anttlsp talks to antt's language server, as `antt lsp` runs it.
package anttlsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"os/exec"
	"strconv"
	"sync"
)

const (
	messageLimit = 64 << 20
	methodKey    = "method"
	paramsKey    = "params"
)

// ErrGone is an antt that ended, or that never started.
var ErrGone = errors.New("antt lsp ended")

var errAnswer = errors.New("antt lsp")

// Client is one running `antt lsp`.
type Client struct {
	cmd      *exec.Cmd
	waiting  map[int]chan answer
	wake     chan struct{}
	done     chan struct{}
	encoding string
	legend   []string
	queue    [][]byte
	last     int
	mu       sync.Mutex
	ended    bool
}

type answer struct {
	failure error
	result  json.RawMessage
}

type incoming struct {
	ID     *int            `json:"id"`
	Error  *failed         `json:"error"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
}

type failed struct {
	Message string `json:"message"`
}

type initialized struct {
	Capabilities capabilities `json:"capabilities"`
}

type capabilities struct {
	PositionEncoding string       `json:"positionEncoding"`
	Tokens           tokenSupport `json:"semanticTokensProvider"`
}

type tokenSupport struct {
	Legend tokenLegend `json:"legend"`
}

type tokenLegend struct {
	Types []string `json:"tokenTypes"`
}

// Start runs cmd and opens the session without waiting for antt. hear gets what antt sends on its
// own, in the order sent and before any answer that follows it. ended runs once antt is gone.
func Start(
	cmd *exec.Cmd,
	hear func(method string, params json.RawMessage),
	ended func(),
) (*Client, error) {
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("antt lsp: %w", err)
	}

	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("antt lsp: %w", err)
	}

	err = cmd.Start()
	if err != nil {
		return nil, fmt.Errorf("antt lsp: %w", err)
	}

	client := &Client{
		cmd: cmd, waiting: map[int]chan answer{}, wake: make(chan struct{}, 1),
		done: make(chan struct{}), legend: nil, queue: nil, encoding: "utf-16", last: 0,
		mu: sync.Mutex{}, ended: false,
	}

	hello := make(chan answer, 1)
	client.send(
		map[string]any{
			"id":      client.register(hello),
			methodKey: "initialize",
			paramsKey: map[string]any{
				"processId": nil, "rootUri": nil, "capabilities": map[string]any{},
			},
		},
	)
	client.Notify("initialized", map[string]any{})

	go client.write(input)

	go func() {
		client.read(bufio.NewReader(output), hello, hear)

		_ = cmd.Process.Kill() //nolint:errcheck // it may have ended
		_ = cmd.Wait()         //nolint:errcheck // how it ended changes nothing

		client.end()
		ended()
	}()

	return client, nil
}

// Done is closed once antt is gone.
func (c *Client) Done() <-chan struct{} { return c.done }

// Legend is the token types antt names, empty until antt said so.
func (c *Client) Legend() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.legend
}

// Kill ends antt now.
func (c *Client) Kill() {
	_ = c.cmd.Process.Kill() //nolint:errcheck // it may have ended
}

// Notify sends antt a notification.
func (c *Client) Notify(method string, params any) {
	c.send(map[string]any{methodKey: method, paramsKey: params})
}

// Call asks antt and waits for the answer, the end of antt or the end of ctx.
func (c *Client) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	reply := make(chan answer, 1)
	number := c.register(reply)
	c.send(map[string]any{"id": number, methodKey: method, paramsKey: params})

	select {
	case got := <-reply:
		return got.result, got.failure
	case <-c.done:
		return nil, ErrGone
	case <-ctx.Done():
		c.Notify("$/cancelRequest", map[string]any{"id": number})

		return nil, fmt.Errorf("antt lsp: %w", ctx.Err())
	}
}

// Encoding is how antt counts the character of a position.
func (c *Client) Encoding() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.encoding
}

func (c *Client) register(reply chan answer) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.last++
	c.waiting[c.last] = reply

	return c.last
}

func (c *Client) send(message map[string]any) {
	message["jsonrpc"] = "2.0"

	body, err := json.Marshal(message)
	if err != nil {
		return
	}

	frame := append(fmt.Appendf(nil, "Content-Length: %d\r\n\r\n", len(body)), body...)

	c.mu.Lock()
	c.queue = append(c.queue, frame)
	c.mu.Unlock()

	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Client) write(input io.WriteCloser) {
	defer func() { _ = input.Close() }() //nolint:errcheck // antt is gone

	for {
		c.mu.Lock()
		queue := c.queue
		c.queue = nil
		c.mu.Unlock()

		for _, frame := range queue {
			_, err := input.Write(frame)
			if err != nil {
				c.Kill()

				return
			}
		}

		select {
		case <-c.wake:
		case <-c.done:
			return
		}
	}
}

func (c *Client) read(
	input *bufio.Reader,
	hello <-chan answer,
	hear func(string, json.RawMessage),
) {
	headers := textproto.NewReader(input)

	for {
		got, err := next(input, headers)
		if err != nil {
			return
		}

		switch {
		case got.Method != "" && got.ID == nil:
			hear(got.Method, got.Params)
		case got.Method == "" && got.ID != nil:
			c.deliver(got)
		default:
		}

		select {
		case first := <-hello:
			c.agree(first.result)
		default:
		}
	}
}

func (c *Client) agree(result json.RawMessage) {
	var said initialized

	if json.Unmarshal(result, &said) != nil {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.legend = said.Capabilities.Tokens.Legend.Types
	if said.Capabilities.PositionEncoding != "" {
		c.encoding = said.Capabilities.PositionEncoding
	}
}

func (c *Client) deliver(got *incoming) {
	c.mu.Lock()
	reply := c.waiting[*got.ID]
	delete(c.waiting, *got.ID)
	c.mu.Unlock()

	if reply == nil {
		return
	}

	out := answer{result: got.Result, failure: nil}
	if got.Error != nil {
		out.failure = fmt.Errorf("%w: %s", errAnswer, got.Error.Message)
	}

	reply <- out
}

func (c *Client) end() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.ended {
		c.ended = true
		close(c.done)
	}
}

func next(input io.Reader, headers *textproto.Reader) (*incoming, error) {
	header, err := headers.ReadMIMEHeader()
	if err != nil {
		return nil, fmt.Errorf("antt lsp: %w", err)
	}

	length, err := strconv.ParseInt(header.Get("Content-Length"), 10, 64)
	if err != nil || length < 0 || length > messageLimit {
		return nil, fmt.Errorf("%w: a message of no usable length", errAnswer)
	}

	body := make([]byte, length)

	_, err = io.ReadFull(input, body)
	if err != nil {
		return nil, fmt.Errorf("antt lsp: %w", err)
	}

	got := new(incoming)

	err = json.Unmarshal(body, got)
	if err != nil {
		return nil, fmt.Errorf("antt lsp: %w", err)
	}

	return got, nil
}
