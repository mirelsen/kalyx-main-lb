package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const recordPageSize = 100

// maxRecordPages stops a runaway page loop. It is not a Cloudflare quota.
var maxRecordPages = 20

type DNSRecord struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Proxied  *bool  `json:"proxied,omitempty"`
	Priority *int   `json:"priority,omitempty"`
}

type DNSRecordInput struct {
	Type     string
	Name     string
	Content  string
	TTL      int
	Proxied  *bool
	Priority *int
}

func (c *Client) ListDNSRecords(ctx context.Context, token, zoneID string) ([]DNSRecord, error) {
	zoneID = strings.TrimSpace(zoneID)
	if zoneID == "" {
		return nil, errors.New("missing zone")
	}
	escaped := url.PathEscape(zoneID)
	all := make([]DNSRecord, 0)
	for page := 1; page <= maxRecordPages; page++ {
		path := fmt.Sprintf("/zones/%s/dns_records?page=%d&per_page=%d", escaped, page, recordPageSize)
		_, env, err := c.do(ctx, token, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		batch, err := decodeDNSRecords(env.Result)
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) == 0 {
			return all, nil
		}
		if env.ResultInfo.TotalPages > 0 && page >= env.ResultInfo.TotalPages {
			return all, nil
		}
		if env.ResultInfo.TotalPages == 0 && len(batch) < recordPageSize {
			return all, nil
		}
		if page == maxRecordPages && (env.ResultInfo.TotalPages > page || len(batch) == recordPageSize) {
			return nil, errRecordListTruncated
		}
	}
	return nil, errRecordListTruncated
}

var errRecordListTruncated = errors.New("cloudflare dns record list stopped before the last page")

func (c *Client) CreateDNSRecord(ctx context.Context, token, zoneID string, in DNSRecordInput) (DNSRecord, error) {
	zoneID = strings.TrimSpace(zoneID)
	if zoneID == "" {
		return DNSRecord{}, errors.New("missing zone")
	}
	body := dnsRecordBody(in)
	path := "/zones/" + url.PathEscape(zoneID) + "/dns_records"
	_, env, err := c.do(ctx, token, http.MethodPost, path, body)
	if err != nil {
		return DNSRecord{}, err
	}
	if len(env.Result) == 0 || string(env.Result) == "null" {
		return DNSRecord{}, errors.New("cloudflare did not return a dns record")
	}
	var raw rawDNSRecord
	if err := json.Unmarshal(env.Result, &raw); err != nil {
		return DNSRecord{}, errors.New("cloudflare dns record was not json")
	}
	return raw.toRecord(), nil
}

func (c *Client) UpdateDNSRecord(ctx context.Context, token, zoneID, recordID string, in DNSRecordInput) (DNSRecord, error) {
	zoneID = strings.TrimSpace(zoneID)
	recordID = strings.TrimSpace(recordID)
	if zoneID == "" || recordID == "" {
		return DNSRecord{}, errors.New("missing zone")
	}
	path := "/zones/" + url.PathEscape(zoneID) + "/dns_records/" + url.PathEscape(recordID)
	_, env, err := c.do(ctx, token, http.MethodPatch, path, dnsRecordBody(in))
	if err != nil {
		return DNSRecord{}, err
	}
	return decodeOneDNSRecord(env.Result)
}

func (c *Client) DeleteDNSRecord(ctx context.Context, token, zoneID, recordID string) error {
	zoneID = strings.TrimSpace(zoneID)
	recordID = strings.TrimSpace(recordID)
	if zoneID == "" || recordID == "" {
		return errors.New("missing zone")
	}
	path := "/zones/" + url.PathEscape(zoneID) + "/dns_records/" + url.PathEscape(recordID)
	_, _, err := c.do(ctx, token, http.MethodDelete, path, nil)
	return err
}

func dnsRecordBody(in DNSRecordInput) map[string]any {
	body := map[string]any{
		"type":    in.Type,
		"name":    in.Name,
		"content": in.Content,
		"ttl":     in.TTL,
	}
	if in.Proxied != nil {
		body["proxied"] = *in.Proxied
	}
	if in.Priority != nil {
		body["priority"] = *in.Priority
	}
	return body
}

func decodeOneDNSRecord(raw json.RawMessage) (DNSRecord, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return DNSRecord{}, errors.New("cloudflare did not return a dns record")
	}
	var item rawDNSRecord
	if err := json.Unmarshal(raw, &item); err != nil {
		return DNSRecord{}, errors.New("cloudflare dns record was not json")
	}
	return item.toRecord(), nil
}

func decodeDNSRecords(raw json.RawMessage) ([]DNSRecord, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []DNSRecord{}, nil
	}
	var batch []rawDNSRecord
	if err := json.Unmarshal(raw, &batch); err != nil {
		return nil, errors.New("cloudflare dns record list was not json")
	}
	out := make([]DNSRecord, 0, len(batch))
	for _, item := range batch {
		out = append(out, item.toRecord())
	}
	return out, nil
}

type rawDNSRecord struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Proxied  *bool  `json:"proxied"`
	Priority *int   `json:"priority"`
}

func (r rawDNSRecord) toRecord() DNSRecord {
	return DNSRecord{
		ID:       r.ID,
		Type:     r.Type,
		Name:     r.Name,
		Content:  r.Content,
		TTL:      r.TTL,
		Proxied:  r.Proxied,
		Priority: r.Priority,
	}
}
