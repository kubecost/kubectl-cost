package query

import (
	"context"
	"encoding/json"
	"fmt"
)

type configsResponse struct {
	Data struct {
		CurrencyCode string `json:"currencyCode"`
	} `json:"data"`
}

// productConfigs is the response of Kubecost v3's /model/productConfigs, which
// is a flat object without a "data" wrapper.
type productConfigs struct {
	ClusterID    string `json:"clusterId"`
	CurrencyCode string `json:"currencyCode"`
}

type CurrencyCodeParameters struct {
	Ctx context.Context

	QueryBackendOptions
}

// usesProductConfigs is true for Kubecost v3, which replaced the clusterInfo
// and getConfigs APIs with productConfigs.
func (o *QueryBackendOptions) usesProductConfigs() bool {
	return !o.UseV2 && !o.OpenCost
}

func (o *QueryBackendOptions) productConfigs(ctx context.Context) (productConfigs, error) {
	var configs productConfigs

	body, err := o.get(ctx, "/model/productConfigs", nil)
	if err != nil {
		return configs, err
	}
	if err := json.Unmarshal(body, &configs); err != nil {
		return configs, fmt.Errorf("failed to unmarshal product configs response: %w", err)
	}

	return configs, nil
}

// QueryCurrencyCode returns the currency Kubecost reports costs in.
func QueryCurrencyCode(p CurrencyCodeParameters) (string, error) {
	if p.usesProductConfigs() {
		configs, err := p.productConfigs(p.Ctx)
		if err != nil {
			return "", err
		}
		if configs.CurrencyCode != "" {
			return configs.CurrencyCode, nil
		}
		// Kubecost v2 also serves productConfigs, but without a currency. This
		// happens if --service-name points at a v2 service without --use-v2.
		// Don't report USD without asking the API that would know.
	}

	body, err := p.get(p.Ctx, "/model/getConfigs", nil)
	if err != nil {
		return "", err
	}
	var resp configsResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("failed to unmarshal configs response: %w", err)
	}

	// Empty currency code is considered equivalent to USD
	if resp.Data.CurrencyCode == "" {
		return "USD", nil
	}

	return resp.Data.CurrencyCode, nil
}
