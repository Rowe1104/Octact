//go:build octact_native && octact_ice_lab

package offlineice

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"octact/core/ports"
)

type courierPlan struct {
	fieldOptions
	local, peer addr
}

func parsePlan(role, network, s string) (courierPlan, error) {
	var p courierPlan
	fields := strings.Split(s, " ")
	if len(fields) < 2 || len(fields) > 3 {
		return p, errDenied
	}
	opts, err := parseField([]string{role, network, fields[0]})
	if err != nil {
		return p, err
	}
	p.fieldOptions = opts
	local := fields[0]
	if len(fields) == 3 {
		local = fields[2]
	}
	p.local, p.peer, err = opts.authorize("allow "+local+" "+fields[1], addr{})
	return p, err
}

func (p courierPlan) hash() string {
	a, b := p.local, p.peer
	if p.issuer {
		a, b = b, a
	}
	return digest([]byte(fmt.Sprintf("%s %t %s %s", courierScope, p.loopback, a, b)))
}

type courier struct {
	courierPlan
	*exchange
	terminal          *fieldConsole
	input             *bufio.Reader
	output            io.Writer
	field             *fieldConsole
	policy            *approval
	identity, receipt []byte
	incoming          packet
}

func (c *courier) prompt(text string) (string, error) {
	if _, err := fmt.Fprintln(c.output, text); err != nil {
		return "", err
	}
	line, err := c.input.ReadSlice('\n')
	if err != nil {
		return "", errMissingCard
	}
	if err = c.terminal.ctx.Err(); err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(line[:len(line)-1]), "\r"), nil
}

func (c *courier) show(label, value string) error {
	if label != "pin" {
		return errDenied
	}
	_, err := fmt.Fprintf(c.output, "My SHA256 %s\nExchange folder %s\n", value, filepath.Base(c.path))
	return err
}

func (c *courier) receive(ctx context.Context, step int) (packet, error) {
	if _, err := fmt.Fprintln(c.output, "Receive", names[step]); err != nil {
		return packet{}, err
	}
	return c.wait(ctx, step)
}

func (c *courier) deliver(ctx context.Context, step int, id, body []byte) error {
	if err := c.publish(ctx, step, id, body); err != nil {
		return err
	}
	_, err := fmt.Fprintln(c.output, "Send", names[step])
	return err
}

func (c *courier) line(ctx context.Context, want string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	switch want {
	case "pin":
		step := 1
		if !c.issuer {
			step = 2
		}
		p, err := c.receive(ctx, step)
		if err != nil {
			return "", err
		}
		c.incoming = p
		// A file may shorten this prompt but cannot extend the signed lifetime.
		if !c.issuer {
			var cancel context.CancelFunc
			c.terminal.ctx, cancel = context.WithDeadline(ctx, time.Unix(c.until, 0))
			defer cancel()
			defer func() { c.terminal.ctx = ctx }()
		}
		permission := "Read the peer's status once."
		if c.issuer {
			permission = "Allow this peer to read local status once."
		}
		if _, err = fmt.Fprintf(c.output, "Bind %s   Publish %s   Peer %s\n%s Check the approved endpoints.\n", c.bind, c.local, c.peer, permission); err != nil {
			return "", err
		}
		s, err := c.prompt("Type TRUST and the full 64-character peer SHA256 from the other screen, separated by a space.")
		pin, ok := strings.CutPrefix(s, "TRUST ")
		if err != nil || !ok {
			return "", errDenied
		}
		return "pin " + pin, nil
	case "allow <own-published> <peer-published>":
		return "allow " + c.local.String() + " " + c.peer.String(), nil
	case "start":
		c.terminal.ctx = ctx
		s, err := c.prompt(fmt.Sprintf("When BOTH screens are ready, type GO together. Handoff expires in %ds.", max(0, c.until-time.Now().Unix())))
		if err != nil || s != "GO" {
			return "", errDenied
		}
		return "start", nil
	}
	return "", errDenied
}

func (c *courier) send(kind string, b []byte) error {
	ctx := c.field.ctx
	if err := ctx.Err(); err != nil {
		return err
	}
	c.terminal.ctx = ctx
	switch kind {
	case "identity":
		if c.issuer {
			c.identity = b
			return nil
		}
		return c.deliver(ctx, 1, b, nil)
	case "offer":
		c.until = c.policy.Until
		return c.deliver(ctx, 2, c.identity, b)
	case "answer":
		if c.until != c.policy.Until {
			return errDenied
		}
		return c.deliver(ctx, 3, nil, b)
	case "accepted":
		return c.deliver(ctx, 4, nil, b)
	case "receipt":
		// Release only after the reader's audit, shutdown and scratch cleanup.
		c.receipt = b
		return nil
	}
	return errDenied
}

func (c *courier) read(ctx context.Context, kind string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch kind {
	case "identity":
		return c.incoming.Identity, nil
	case "offer":
		return c.incoming.Payload, nil
	case "answer", "accepted", "receipt":
		step := map[string]int{"answer": 3, "accepted": 4, "receipt": 5}[kind]
		p, err := c.receive(ctx, step)
		return p.Payload, err
	}
	return nil, errDenied
}

func (c *courier) finish(ctx context.Context) error {
	ctx, cancel := context.WithDeadline(ctx, time.Unix(c.until, 0))
	defer cancel()
	c.terminal.ctx = ctx
	if c.issuer {
		_, err := fmt.Fprintln(c.output, "Verified signed receipt. Inbound grant revoked. Reverse read denied.")
		return err
	}
	if len(c.receipt) == 0 {
		return errDenied
	}
	if err := c.deliver(ctx, 5, nil, c.receipt); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(c.output, "Read verified. Outbound grant forgotten. The issuer must verify the receipt."); err != nil {
		return err
	}
	s, err := c.prompt("After the issuer confirms revocation and exit, type DONE to remove the outgoing receipt.")
	if err != nil || s != "DONE" {
		return errDenied
	}
	return ctx.Err()
}

// Courier runs one foreground field session without a child process, line
// forwarding, external image, discovery service or recipient-supplied target.
func Courier(parent context.Context, sys ports.CourierPlatform, args []string, in, out, stderr *os.File) (code int) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	terminal := &fieldConsole{ctx: ctx, sys: sys, in: in}
	c := &courier{terminal: terminal, input: bufio.NewReaderSize(terminal, 1024), output: fieldOutput{terminal, out, 500 * time.Millisecond}}
	defer func() {
		result := "not-started"
		if c.exchange != nil {
			result = "removed"
			if c.exchange.close() != nil {
				code = 3
				result = "unconfirmed"
			}
		}
		if code != 3 && parent.Err() == context.Canceled {
			code = 130
		}
		final, end := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer end()
		text := fmt.Sprintf("exchange_cleanup=%s exit=%d\n", result, code)
		if n, err := sys.WriteOutput(final, stderr, []byte(text)); err != nil || n != len(text) {
			code = 3
		}
	}()
	if len(args) != 2 || args[0] != "read" && args[0] != "issue" || args[1] != "loopback" && args[1] != "routed" {
		fmt.Fprintln(c.output, "p3courier <issue|read> <loopback|routed>")
		return 2
	}
	if _, err := fmt.Fprintln(c.output, "P3 Courier / status only /", args[0], args[1]); err != nil {
		return 1
	}
	line, err := c.prompt("Enter approved LOCAL PEER [LOCAL-PUBLISHED] UDP endpoints. Use IP:port or [IPv6]:port.")
	if err != nil {
		return 1
	}
	c.courierPlan, err = parsePlan(args[0], args[1], line)
	if err != nil {
		return 2
	}
	c.exchange, err = createExchange(sys, c.hash())
	if err != nil {
		fmt.Fprintln(c.output, "STOP exchange folder unavailable or cleanup unconfirmed.")
		return 3
	}
	fieldArgs := []string{args[0], args[1], c.bind.String()}
	code = fieldStatus(ctx, sys, fieldArgs, in, nil, stderr, func(console *fieldConsole, p *approval) fieldChannel {
		c.field, c.policy = console, p
		return c
	}, nil)
	if code == 0 && c.finish(ctx) != nil {
		return 1
	}
	return code
}
