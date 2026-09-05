package pricing

import "github.com/nguyenha935/manager-key-pro/internal/store"

// PricingBaseAlias is a local alias so tests build rows without repeating the
// store package name.
type PricingBaseAlias = store.PricingBase

// toStoreRows is the identity helper matching the alias.
func toStoreRows(rows ...store.PricingBase) []store.PricingBase { return rows }
