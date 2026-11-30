package util

import (
	"io"

	"github.com/sirupsen/logrus"
)

type logrusHook struct{ log *Logger }

// RouteLogrus forwards all entries of a logrus logger to the evcc logger,
// keeping prefix and level filtering.
func RouteLogrus(l *logrus.Logger, log *Logger) {
	l.SetLevel(logrus.TraceLevel)
	l.SetOutput(io.Discard)
	l.AddHook(logrusHook{log})
}

func (logrusHook) Levels() []logrus.Level { return logrus.AllLevels }

func (h logrusHook) Fire(e *logrus.Entry) error {
	switch e.Level {
	case logrus.PanicLevel, logrus.FatalLevel, logrus.ErrorLevel:
		h.log.ERROR.Println(e.Message)
	case logrus.WarnLevel:
		h.log.WARN.Println(e.Message)
	case logrus.InfoLevel:
		h.log.INFO.Println(e.Message)
	case logrus.DebugLevel:
		h.log.DEBUG.Println(e.Message)
	default:
		h.log.TRACE.Println(e.Message)
	}
	return nil
}
