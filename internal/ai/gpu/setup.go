package gpu

import (
	"context"
	"fmt"
)

// Result says where Setup put the files and which card indexing will use.
type Result struct {
	Dir     string `json:"dir"`
	Adapter string `json:"adapter"`
}

// Setup installs the files into DefaultDir. It is what `zenith gpu setup`,
// `zenith-mcp gpu-setup` and the Python and Node packages run.
func Setup(ctx context.Context, say func(string)) (Result, error) {
	best, ok := Best(Adapters())
	if !ok {
		return Result{}, fmt.Errorf("zenith: no graphics card found; GPU indexing needs Windows on x64")
	}
	dir := DefaultDir()
	if err := Install(ctx, dir, say); err != nil {
		return Result{}, err
	}
	return Result{Dir: dir, Adapter: best.Name}, nil
}
