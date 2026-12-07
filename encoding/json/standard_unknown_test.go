package json

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/viant/x/shape"
)

func TestStandardUnknownPolicyNestedChoicesAndMaps(t *testing.T) {
	type item struct {
		Mode int `json:"mode" choice:"1:ENABLED" choice:"2:DISABLED" enumAccept:"literal" enumStyle:"literal"`
	}
	type envelope struct {
		Items  []item          `json:"items"`
		ByName map[string]item `json:"byName"`
	}
	for _, raw := range []string{
		`{"items":[{"mode":"ENABLED","extra":true}]}`,
		`{"byName":{"arbitrary-key":{"mode":"DISABLED","extra":true}}}`,
	} {
		var strict envelope
		err := UnmarshalStandard([]byte(raw), &strict, WithUnknownFieldPolicy(ErrorOnUnknown))
		require.ErrorContains(t, err, `json: unknown field "extra"`)
		var ordinary envelope
		require.NoError(t, UnmarshalStandard([]byte(raw), &ordinary))
	}
	var valid envelope
	require.NoError(t, UnmarshalStandard([]byte(`{"items":[{"mode":"ENABLED"}],"byName":{"arbitrary-key":{"mode":"DISABLED"}}}`), &valid, WithUnknownFieldPolicy(ErrorOnUnknown)))
	require.Equal(t, 1, valid.Items[0].Mode)
	require.Equal(t, 2, valid.ByName["arbitrary-key"].Mode)
	var typed struct {
		ID int `json:"id"`
	}
	require.Error(t, UnmarshalStandard([]byte(`{"id":"7"}`), &typed, WithUnknownFieldPolicy(ErrorOnUnknown)), "strict unknown policy must retain ordinary numeric decoding")
}

func TestStandardUnknownPolicyRecursiveBody(t *testing.T) {
	type presence struct {
		Value bool
	}
	type node struct {
		Value   *string   `json:"value"`
		Nodes   []*node   `json:"nodes,omitempty"`
		Private string    `json:"-"`
		Has     *presence `json:"-" setMarker:"true"`
	}
	type envelope struct {
		Tree *node `json:"tree"`
	}
	walker, err := shape.CompileRewrite(reflect.TypeFor[envelope]())
	require.NoError(t, err)
	metadata, err := walker.RewriteRepresentation(func(_ string, _ reflect.Type, field *shape.FieldMetadata) (*shape.FieldMetadata, error) {
		if field.Name == "Tree" {
			return &shape.FieldMetadata{Name: field.Name, Tag: `json:"root"`}, nil
		}
		return nil, nil
	})
	require.NoError(t, err)
	// The shape owner disallows edits within a recursive cycle, so a caller
	// projection cannot produce a restricted recursive back-edge.
	for _, tag := range []reflect.StructTag{`json:"-"`, `json:"renamed"`} {
		restricted, err := walker.RewriteRepresentation(func(_ string, _ reflect.Type, field *shape.FieldMetadata) (*shape.FieldMetadata, error) {
			if field.Name == "Value" {
				return &shape.FieldMetadata{Name: field.Name, Tag: tag}, nil
			}
			return nil, nil
		})
		require.ErrorContains(t, err, "rewriting recursive type")
		require.Nil(t, restricted)
	}

	for _, tc := range []struct {
		name     string
		member   string
		metadata *shape.Representation
	}{
		{name: "linked", member: "tree"},
		{name: "projected", member: "root", metadata: metadata},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := []Option{WithUnknownFieldPolicy(ErrorOnUnknown), WithPresenceTracking(true), WithRepresentation(tc.metadata)}
			var valid envelope
			raw := `{"` + tc.member + `":{"nodes":[{"nodes":[{"value":"first","value":null}]}]}}`
			require.NoError(t, UnmarshalStandard([]byte(raw), &valid, options...))
			child := valid.Tree.Nodes[0]
			require.Nil(t, child.Has)
			require.Nil(t, child.Nodes[0].Value)
			require.True(t, child.Nodes[0].Has.Value)

			for _, member := range []string{"unknown", "private"} {
				var invalid envelope
				raw = `{"` + tc.member + `":{"nodes":[{"nodes":[{"` + member + `":true}]}]}}`
				require.ErrorContains(t, UnmarshalStandard([]byte(raw), &invalid, options...), `json: unknown field "`+member+`"`)
			}
			var invalidEnvelope envelope
			raw = `{"` + tc.member + `":{"nodes":[{"nodes":[{"value":"truncated`
			require.Error(t, UnmarshalStandard([]byte(raw), &invalidEnvelope, options...))
			require.Nil(t, invalidEnvelope.Tree)
			if tc.metadata != nil {
				require.ErrorContains(t, UnmarshalStandard([]byte(`{"tree":{"nodes":[{"nodes":[{"value":"hidden"}]}]}}`), &invalidEnvelope, options...), `json: unknown field "tree"`)
			}
		})
	}
}
