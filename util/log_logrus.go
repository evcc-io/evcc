package util

import (
	"io"

	"github.com/sirupsen/logrus"
)

type logrusHook struct{ log *Logger }

// RouteLogrus forwards entries of a logrus logger to the evcc logger.
// Errors are dropped since callers handle them, warnings go to debug,
// everything else to trace.
func RouteLogrus(l *logrus.Logger, log *Logger) {
	l.SetLevel(logrus.TraceLevel)
	l.SetOutput(io.Discard)
	l.AddHook(logrusHook{log})
}

func (logrusHook) Levels() []logrus.Level {
	return []logrus.Level{logrus.WarnLevel, logrus.InfoLevel, logrus.DebugLevel, logrus.TraceLevel}
}

func (h logrusHook) Fire(e *logrus.Entry) error {
	if e.Level == logrus.WarnLevel {
		h.log.DEBUG.Println(e.Message)
	} else {
		h.log.TRACE.Println(e.Message)
	}
	return nil
}
