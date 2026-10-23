package docker

import (
	"context"
	"errors"
	"net/url"
	"time"
)

type DiskImage struct {
	ID                    string `json:"Id"`
	RepoTags, RepoDigests []string
	Size, SharedSize      int64
	Containers            int
}

type DiskVolume struct {
	Name      string
	Labels    map[string]string
	UsageData *struct{ Size int64 }
}

type DiskUsage struct {
	LayersSize int64
	Images     []DiskImage
	Volumes    []DiskVolume
}

func (c *Client) DiskUsage(ctx context.Context) (DiskUsage, error) {
	var result DiskUsage
	err := c.jsonTimeout(ctx, "GET", c.API+"/system/df", nil, &result, time.Minute)
	return result, err
}

// Remove only the confirmed image. Docker refuses images used by any container;
// noprune also prevents implicit deletion of unconfirmed parent images.
func (c *Client) RemoveImage(ctx context.Context, id string) error {
	if !sha256Digest.MatchString(id) {
		return errors.New("identifiant d’image invalide")
	}
	return c.jsonTimeout(ctx, "DELETE", c.API+"/images/"+url.PathEscape(id)+"?force=false&noprune=true", nil, nil, 90*time.Second)
}
