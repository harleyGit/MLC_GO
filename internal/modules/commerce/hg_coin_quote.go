package commerce

import (
	config "MLC_GO/internal/pkg/config"
	q "MLC_GO/internal/pkg/mysql/queries"
	"context"
	"database/sql"
	"errors"
	"os"
	"strconv"
)

// hgQuoteCoinEstimate 仅试算本人余额和配置换算值；模拟交易从不扣减或占用真实钱包。
func hgQuoteCoinEstimate(ctx context.Context, db hgTemplateQuerier, user string, requested uint64, quote *HGOrderQuote) error {
	if !config.IsCommerceDebugTradingEnabled() {
		return ErrHGPaymentUnavailable
	}
	rate, rateErr := strconv.ParseUint(os.Getenv("MLC_COMMERCE_QUOTE_COINS_PER_CENT"), 10, 16)
	capBPS, capErr := strconv.ParseInt(os.Getenv("MLC_COMMERCE_QUOTE_COIN_CAP_BPS"), 10, 16)
	if rateErr != nil || capErr != nil || rate < 1 || rate > 10000 || capBPS < 1 || capBPS > 10000 {
		return ErrHGPaymentUnavailable
	}
	var balance uint64
	err := db.QueryRowContext(ctx, q.SelectCoinWalletSQL, user).Scan(&balance)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	discount := min(int64(min(requested, balance)/rate), quote.TotalCent*capBPS/10000, quote.TotalCent-1)
	quote.CoinEstimateCent = &discount
	quote.CoinBalance = strconv.FormatUint(balance, 10)
	return nil
}
