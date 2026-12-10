package bank

import (
	"time"

	"nightwatch/pkg/jsonx"
)

// TryConsumeHoldCapacity checks whether a HOLD at ts can take one slot of this Dhaka clock hour's
// analyst hold capacity. If capacity is available, it consumes one slot permanently and returns true.
// If capacity is exhausted, it consumes nothing and returns false.
func (l *Ledger) TryConsumeHoldCapacity(ts time.Time) bool {
	hourKey := ts.In(jsonx.DhakaLoc).Format("2006-01-02T15")
	if l.HoldsByHour[hourKey] >= l.HoldCapacityPerHour {
		return false
	}
	l.HoldsByHour[hourKey]++
	return true
}

// ReserveHold reduces sender's available balance and stores an open hold reservation under seq.
func (l *Ledger) ReserveHold(seq int64, senderAcct string, amount int64, isInternal bool, receiverAcct string) {
	l.Balances[senderAcct] -= amount
	l.OpenHolds[seq] = OpenHold{
		SenderAccountID:    senderAcct,
		Amount:             amount,
		IsInternalTransfer: isInternal,
		ReceiverAccountID:  receiverAcct,
	}
}
