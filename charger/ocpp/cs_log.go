package ocpp

import (
	"fmt"
	"strings"

	"github.com/evcc-io/evcc/util"
)

// Logger adapts the ocpp-go library log to TRACE, keeping only sent and received messages
type Logger struct {
	Log *util.Logger
}

func (l Logger) print(s string) {
	// for _, p := range []string{
	// 	"completed request",
	// 	"dispatched request",
	// 	"enqueued CALL",
	// 	"handling incoming",
	// 	"sent CALL",
	// 	"started timeout",
	// 	"timeout canceled",
	// } {
	// 	if strings.HasPrefix(s, p) {
	// 		return
	// 	}
	// }

	var ok bool
	if s, ok = strings.CutPrefix(s, "sent JSON message to"); ok {
		s = "send" + s
	} else if s, ok = strings.CutPrefix(s, "received JSON message from"); ok {
		s = "recv" + s
	}
	if ok {
		l.Log.TRACE.Println(s)
	}
}

func (l Logger) Debug(args ...any) {
	l.print(fmt.Sprintln(args...))
}

func (l Logger) Debugf(f string, args ...any) {
	l.print(fmt.Sprintf(f, args...))
}

func (l Logger) Info(args ...any) {
	l.print(fmt.Sprintln(args...))
}

func (l Logger) Infof(f string, args ...any) {
	l.print(fmt.Sprintf(f, args...))
}

func (l Logger) Error(args ...any) {
	l.print(fmt.Sprintln(args...))
}

func (l Logger) Errorf(f string, args ...any) {
	l.print(fmt.Sprintf(f, args...))
}
