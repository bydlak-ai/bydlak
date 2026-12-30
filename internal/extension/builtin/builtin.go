// Package builtin registers sample extensions that ship with bydlak.
package builtin

import (
	"context"
	"fmt"
	"reflect"
	"runtime"

	"github.com/bydlak-ai/bydlak/internal/extension"
	"github.com/bydlak-ai/bydlak/internal/tool"
	"github.com/bydlak-ai/bydlak/internal/tool/jsonschema"
)

// All returns the built-in extensions loaded by piwire.
func All() []extension.Extension {
	return []extension.Extension{VersionExt}
}

type versionArgs struct {
	Detail bool `json:"detail,omitempty" desc:"Include Go runtime version."`
}

// VersionExt registers a read-only bydlak_version tool.
func VersionExt(api extension.API) error {
	schema, err := jsonschema.Reflect(reflect.TypeOf(versionArgs{}))
	if err != nil {
		return err
	}
	spec := tool.NewSpec("bydlak_version", "Return the bydlak host version string.", true,
		func(_ context.Context, a versionArgs) (string, error) {
			if a.Detail {
				return fmt.Sprintf("bydlak pi (go %s)", runtime.Version()), nil
			}
			return "bydlak pi", nil
		})
	return api.RegisterTool(spec, schema)
}
