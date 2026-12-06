package unmarshal

import (
	"context"
	"errors"
	"github.com/stretchr/testify/require"
	"reflect"
	"strings"
	"testing"
	"time"
)

type diagnosticOrder struct {
	Name string     `json:"name"`
	Date *time.Time `json:"date" format:"timeInputLayouts=2006-01-02"`
	Mode *string    `json:"mode" choice:"0:ASAP" choice:"1:EVEN" enumAccept:"scalar" enumStyle:"literal"`
}

func TestTypedBodyRejection(t *testing.T) {
	d := NewStandardDecoder(nil)
	typ := reflect.TypeFor[[]*diagnosticOrder]()
	raw := []byte(`[{"mode":"other","name":"after invalid mode"},{"date":true,"mode":{"name":"sensitive"}}]`)
	var strict []*diagnosticOrder
	require.Error(t, d.Unmarshal(raw, &strict))
	ownerErr := errors.New("invalid body")
	p := InputRejection{Select: func(owner reflect.Type, field string) bool {
		return owner == reflect.TypeFor[diagnosticOrder]() && (field == "Date" || field == "Mode")
	}}
	p.Reject = func(value any, issues []InputFailure) error {
		require.Equal(t, "after invalid mode", value.([]*diagnosticOrder)[0].Name)
		require.Len(t, issues, 3)
		for i, want := range []struct {
			index  int
			field  string
			kind   reflect.Kind
			scalar string
		}{{0, "Mode", reflect.String, "other"}, {1, "Date", reflect.Bool, ""}, {1, "Mode", reflect.Map, ""}} {
			require.Len(t, issues[i].Path, 2)
			require.Equal(t, want.index, issues[i].Path[0].Index)
			require.Equal(t, want.field, issues[i].Path[1].Field)
			require.Equal(t, want.kind, issues[i].Kind)
			require.Equal(t, want.scalar, issues[i].Scalar)
		}
		return ownerErr
	}
	result, err := d.DecodeForValidation(t.Context(), raw, typ, p)
	require.Nil(t, result)
	require.ErrorIs(t, err, ownerErr)
	var calls int
	p.Reject = func(any, []InputFailure) error { calls++; return nil }
	for _, tc := range []struct {
		name, input string
		callback    bool
	}{
		{"resolver returns nil", `[{"mode":"other"}]`, true},
		{"syntax failure", `[{"mode":"other"},]`, false},
		{"unrelated type failure", `[{"mode":"other","name":{}}]`, false},
		{"too many issues", "[" + strings.Repeat(`{"mode":"other"},`, 64) + `{"mode":"other"}]`, false},
		{"long scalar", `[{"mode":"` + strings.Repeat("x", 1025) + `"}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := calls
			result, err := d.DecodeForValidation(t.Context(), []byte(tc.input), typ, p)
			require.Error(t, err)
			require.Nil(t, result)
			require.Equal(t, tc.callback, calls != before)
		})
	}
	p.Reject = func(any, []InputFailure) error { panic("fault") }
	result, err = d.DecodeForValidation(t.Context(), raw, typ, p)
	require.Nil(t, result)
	require.Error(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err = d.DecodeForValidation(ctx, raw, typ, p)
	require.Nil(t, result)
	require.ErrorIs(t, err, context.Canceled)
	result, err = d.DecodeForValidation(t.Context(), []byte(`[{"mode":1,"date":"2026-12-07"}]`), typ, p)
	require.NoError(t, err)
	require.Equal(t, "EVEN", *result.([]*diagnosticOrder)[0].Mode)
}

func TestSelectorPanicIsRejected(t *testing.T) {
	d := NewStandardDecoder(nil)
	policy := InputRejection{
		Select: func(reflect.Type, string) bool { panic("private selector implementation detail") },
		Reject: func(any, []InputFailure) error { t.Fatal("rejection callback reached"); return nil },
	}
	result, err := d.DecodeForValidation(t.Context(), []byte(`[{"mode":"unavailable"}]`), reflect.TypeFor[[]*diagnosticOrder](), policy)
	require.Nil(t, result)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private selector")
}
