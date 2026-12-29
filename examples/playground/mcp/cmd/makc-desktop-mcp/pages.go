package main

import (
	"crypto/rand"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const pageTTL = 2 * time.Minute

var errStalePage = errors.New("the tree_id is not current; start again with the first page")

type observeInput struct {
	TreeID     string `json:"tree_id,omitempty" jsonschema:"Tree ID returned by the first page. Omit for a fresh observation."`
	NodeOffset int    `json:"node_offset,omitempty" jsonschema:"Zero-based start of a later page, usually next_offset. Omit for the first page."`
}

type pageBinding struct {
	owner       *mcp.ServerSession
	id          string
	fingerprint string
	expires     time.Time
}

func (s *observations) beginPage(owner *mcp.ServerSession, input observeInput, now time.Time) error {
	if input.NodeOffset < 0 || input.NodeOffset >= maxTreeNodes {
		return errors.New("node_offset is outside the supported tree range")
	}
	if input.NodeOffset == 0 {
		if input.TreeID != "" {
			return errors.New("omit tree_id when starting a fresh observation")
		}
		s.page = nil
		return nil
	}
	if !s.page.current(owner, input.TreeID, now) {
		return errStalePage
	}
	return nil
}

func (p *pageBinding) current(owner *mcp.ServerSession, id string, now time.Time) bool {
	return p != nil && p.owner == owner && p.id == id && now.Before(p.expires)
}

func (s *observations) endPage(owner *mcp.ServerSession, input observeInput, out *observation, now time.Time) error {
	if input.NodeOffset == 0 {
		s.page = &pageBinding{
			owner: owner, id: rand.Text(), fingerprint: out.TreeFingerprint, expires: now.Add(pageTTL),
		}
	} else if !s.page.current(owner, input.TreeID, now) || s.page.fingerprint != out.TreeFingerprint {
		s.page = nil
		return errors.New("the window tree changed or paging expired; start again with the first page")
	}
	out.TreeID = s.page.id
	return nil
}
