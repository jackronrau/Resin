package source

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"

	"github.com/Resinat/Resin/internal/ext/extconfig"
)

type stopForumSpam struct{ provider }

// NewStopForumSpam returns the StopForumSpam IP listing source.
func NewStopForumSpam() Source {
	return &stopForumSpam{provider{
		name: extconfig.SourceStopForumSpam, category: CategoryRisk, limiter: NewLimiter(1, 1),
	}}
}

func (s *stopForumSpam) Query(ctx context.Context, f Fetcher, ip netip.Addr) (Result, error) {
	body, err := f.Get(ctx, "https://api.stopforumspam.org/api?ip="+ip.String()+"&json", nil)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", s.Name(), err)
	}
	var response struct {
		Success int `json:"success"`
		IP      struct {
			Appears   *int     `json:"appears"`
			Frequency *float64 `json:"frequency"`
		} `json:"ip"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return Result{}, fmt.Errorf("%s: decode response: %w", s.Name(), err)
	}
	if response.Success != 1 {
		return Result{}, fmt.Errorf("%s: success flag %d", s.Name(), response.Success)
	}
	if response.IP.Appears == nil || (*response.IP.Appears != 0 && *response.IP.Appears != 1) {
		return Result{}, fmt.Errorf("%s: missing or invalid ip.appears", s.Name())
	}
	return Result{
		Source:       s.Name(),
		SFSAppears:   new(*response.IP.Appears == 1),
		SFSFrequency: response.IP.Frequency,
		Raw:          body,
	}, nil
}
