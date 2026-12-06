package unmarshal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
)

type InputStep struct {
	// Owner and Field identify the compiled Go field. Name is the admitted JSON key.
	Owner reflect.Type
	Field string
	Name  string
	// Index is used when Owner is nil, for a slice or array member.
	Index int
}

type InputFailure struct {
	Path []InputStep
	// Kind identifies the JSON token without exposing an object or array body.
	Kind reflect.Kind
	// Scalar is retained only for a rejected string or number.
	Scalar string
}

type InputRejection struct {
	// Select is consulted only for a conversion error on a declared date or enum.
	Select func(owner reflect.Type, field string) bool
	// Reject receives a private, incomplete value used exclusively to choose an error.
	Reject func(value any, failures []InputFailure) error
}

// DecodeForValidation decodes into fresh storage. A failed conversion can be
// explained by the owning route, but can never produce a successful value.
func (d *StandardDecoder) DecodeForValidation(ctx context.Context, data []byte, target reflect.Type, policy InputRejection) (result any, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if target == nil || policy.Select == nil || policy.Reject == nil {
		return nil, errors.New("missing typed body validation policy")
	}
	state := &rejectionState{ctx: ctx, policy: policy}
	// Owner code must not turn a binder rejection into a successful value or expose panic details.
	defer func() {
		if recover() != nil {
			result = nil
			err = state.first
			if err == nil {
				err = errors.New("typed body validation failed")
			}
		}
	}()
	value := reflect.New(target)
	if err = d.unmarshal(data, value.Interface(), state); err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if state.first == nil {
		return value.Elem().Interface(), nil
	}
	if state.exhausted {
		return nil, state.first
	}
	// A faulty owner callback cannot convert a rejection into an accepted body.
	err = policy.Reject(value.Elem().Interface(), state.issues)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err == nil {
		err = state.first
	}
	return nil, err
}

type rejectionState struct {
	ctx       context.Context
	policy    InputRejection
	path      []InputStep
	issues    []InputFailure
	first     error
	exhausted bool
}

func (s *rejectionState) push(step InputStep) bool {
	if len(s.path) >= 64 {
		s.exhausted = true
		return false
	}
	s.path = append(s.path, step)
	return true
}
func (s *rejectionState) pop(pushed bool) {
	if pushed {
		s.path = s.path[:len(s.path)-1]
	}
}

func (s *rejectionState) record(owner reflect.Type, field, name string, raw []byte, failure error) bool {
	if s == nil || s.exhausted || s.ctx.Err() != nil || !s.policy.Select(owner, field) {
		return false
	}
	if len(s.path) >= 64 || len(s.issues) >= 64 {
		s.exhausted = true
		return false
	}
	token := bytes.TrimSpace(raw)
	if len(token) == 0 {
		return false
	}
	issue := InputFailure{}
	switch token[0] {
	case '{':
		issue.Kind = reflect.Map
	case '[':
		issue.Kind = reflect.Slice
	case 't', 'f':
		issue.Kind = reflect.Bool
	case '"':
		if len(token) > 1024 {
			s.exhausted = true
			return false
		}
		issue.Kind = reflect.String
		if json.Unmarshal(token, &issue.Scalar) != nil {
			return false
		}
	case 'n':
		issue.Kind = reflect.Invalid
	default:
		if len(token) > 128 {
			s.exhausted = true
			return false
		}
		issue.Kind = reflect.Float64
		issue.Scalar = string(token)
	}
	issue.Path = make([]InputStep, len(s.path)+1)
	copy(issue.Path, s.path)
	issue.Path[len(s.path)] = InputStep{Owner: owner, Field: field, Name: name}
	s.issues = append(s.issues, issue)
	if s.first == nil {
		s.first = failure
	}
	return true
}
