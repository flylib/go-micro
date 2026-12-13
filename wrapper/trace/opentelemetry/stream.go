package opentelemetry

import (
	"errors"
	"io"
	"sync"

	"github.com/flylib/go-micro/client"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// CloseSend only half-closes a bidirectional stream. The final response
// and its status may arrive later, even after Send reports EOF.
type tracedStream struct {
	client.Stream
	span trace.Span
	stop func() bool
	once sync.Once
}

func (s *tracedStream) finish(err error) {
	s.once.Do(func() {
		if err != nil && !errors.Is(err, io.EOF) {
			s.span.SetStatus(codes.Error, err.Error())
			s.span.RecordError(err)
		}
		s.span.End()
	})
}

func (s *tracedStream) Send(msg interface{}) error {
	err := s.Stream.Send(msg)
	if err != nil && !errors.Is(err, io.EOF) {
		s.stop()
		s.finish(err)
	}
	return err
}

func (s *tracedStream) Recv(msg interface{}) error {
	err := s.Stream.Recv(msg)
	if err != nil {
		s.stop()
		s.finish(err)
	}
	return err
}

func (s *tracedStream) Close() error {
	s.stop()
	err := s.Stream.Close()
	s.finish(err)
	return err
}
