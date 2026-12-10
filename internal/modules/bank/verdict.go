package bank

import "nightwatch/internal/model"

// ApplyVerdict processes an ANALYST_VERDICT event:
//   - If ref_seq is an open HOLD: FRAUD releases the reservation back to sender (even if frozen);
//     LEGIT captures the debit and credits the receiver on an INTERNAL transfer. The hold then closes.
//   - FRAUD on any already-processed TRANSFER (whatever its decision or hold state) permanently marks
//     counterparty.account_id as confirmed fraud for subsequent events in this session.
func (l *Ledger) ApplyVerdict(ev *model.Event) {
	if ev.RefSeq == nil || ev.Verdict == nil {
		return
	}
	refSeq := *ev.RefSeq
	verdict := *ev.Verdict

	if hold, ok := l.OpenHolds[refSeq]; ok {
		switch verdict {
		case "FRAUD":
			l.Balances[hold.SenderAccountID] += hold.Amount
		case "LEGIT":
			if hold.IsInternalTransfer {
				l.Balances[hold.ReceiverAccountID] += hold.Amount
			}
		}
		delete(l.OpenHolds, refSeq)
	}

	if verdict == "FRAUD" {
		if payeeAcct, isTransfer := l.ProcessedTransfers[refSeq]; isTransfer {
			l.ConfirmedFraud[payeeAcct] = true
		}
	}
}
