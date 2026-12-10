package fact

import "nightwatch/internal/model"

// FeatureKind classifies how a history feature aggregates matching events.
type FeatureKind uint8

const (
	KindCount FeatureKind = iota + 1
	KindSumAmount
	KindMaxAmount
	KindDistinct
	KindMinsSince
	KindLatestValue
)

// KeyExtractor specifies which field links past events to the current event.
type KeyExtractor uint8

const (
	KeyAccountID KeyExtractor = iota + 1
	KeyCustomerID
	KeyCardID
	KeyDeviceID
	KeyCounterpartyAccountID
)

// FilterKind specifies optional per-event filtering inside a feature.
type FilterKind uint8

const (
	FilterNone FilterKind = iota
	FilterFirstSeenNull
	FilterAmountLTE100
	FilterAmountGTE10000
	FilterLoginFailed
	FilterLoginSuccess
)

// FieldSelector specifies which field is counted for distinct or extracted for latest-value features.
type FieldSelector uint8

const (
	FieldNone FieldSelector = iota
	FieldAccountID
	FieldCustomerID
	FieldAgentID
	FieldDeviceID
	FieldMemo
	FieldMethod
	FieldNewDeviceID
)

// FeatureDef represents one row of the Rule Language §2 feature table as pure data.
type FeatureDef struct {
	Kind           FeatureKind
	Types          []model.EventType
	Key            KeyExtractor
	Filter         FilterKind
	WindowMins     int64 // 0 for unbounded MinsSince / LatestValue features
	IncludeCurrent bool
	Field          FieldSelector
}

// OutEventTypes defines OUT = TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY.
var OutEventTypes = []model.EventType{
	model.TypeTransfer,
	model.TypeMFSCashout,
	model.TypeCardTxn,
	model.TypeBillPay,
}

// EventFieldSet contains the exact 36 event.<path> keywords defined in Rule Language §2.
var EventFieldSet = map[string]bool{
	"event.type":                        true,
	"event.amount":                      true,
	"event.account_id":                  true,
	"event.customer.id":                 true,
	"event.customer.segment":            true,
	"event.customer.age_band":           true,
	"event.customer.account_age_days":   true,
	"event.customer.last_active_days":   true,
	"event.customer.avg_monthly_out":    true,
	"event.customer.home_geo":           true,
	"event.geo":                         true,
	"event.device_id":                   true,
	"event.rail":                        true,
	"event.memo":                        true,
	"event.counterparty.account_id":     true,
	"event.counterparty.bank":           true,
	"event.counterparty.name":           true,
	"event.counterparty.first_seen":     true,
	"event.agent_id":                    true,
	"event.card_id":                     true,
	"event.merchant.id":                 true,
	"event.merchant.category":           true,
	"event.merchant.country":            true,
	"event.entry_mode":                  true,
	"event.biller_category":             true,
	"event.source":                      true,
	"event.source_country":              true,
	"event.success":                     true,
	"event.old_device_id":               true,
	"event.new_device_id":               true,
	"event.method":                      true,
	"event.beneficiary.account_id":      true,
	"event.beneficiary.bank":            true,
	"event.beneficiary.name":            true,
	"event.ref_seq":                     true,
	"event.verdict":                     true,
}

// BuiltInFactSet contains the exact 8 built-in facts defined in Rule Language §2.
var BuiltInFactSet = map[string]bool{
	"account.balance":                         true,
	"txn.hour":                                true,
	"txn.geo_is_home":                         true,
	"txn.amount_pct_of_monthly_avg":           true,
	"counterparty.is_new":                     true,
	"counterparty.first_seen_days":            true,
	"counterparty.confirmed_fraud":            true,
	"counterparty.mins_since_beneficiary_add": true,
}

// FeatureTable defines all 49 f.* features from Rule Language §2 as a single data table.
var FeatureTable = map[string]FeatureDef{
	// Outgoing counts by account_id
	"f.out_count_10m": {Kind: KindCount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 10},
	"f.out_count_15m": {Kind: KindCount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 15},
	"f.out_count_20m": {Kind: KindCount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 20},
	"f.out_count_25m": {Kind: KindCount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 25},
	"f.out_count_30m": {Kind: KindCount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 30},
	"f.out_cnt_60m":   {Kind: KindCount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 60},

	// Outgoing sums by account_id
	"f.out_sum_15m":     {Kind: KindSumAmount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 15},
	"f.out_sum_30m":     {Kind: KindSumAmount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 30},
	"f.out_sum_60m":     {Kind: KindSumAmount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 60},
	"f.out_sum_90m":     {Kind: KindSumAmount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 90},
	"f.out_sum_30m_inc": {Kind: KindSumAmount, Types: OutEventTypes, Key: KeyAccountID, WindowMins: 30, IncludeCurrent: true},
	"f.out_new_sum_90m": {Kind: KindSumAmount, Types: []model.EventType{model.TypeTransfer}, Key: KeyAccountID, Filter: FilterFirstSeenNull, WindowMins: 90},

	// Transfer / bill / cashout account & customer features
	"f.tr_max_60m":     {Kind: KindMaxAmount, Types: []model.EventType{model.TypeTransfer}, Key: KeyAccountID, WindowMins: 60},
	"f.bills_20m":      {Kind: KindCount, Types: []model.EventType{model.TypeBillPay}, Key: KeyAccountID, WindowMins: 20},
	"f.cashouts_10m":   {Kind: KindCount, Types: []model.EventType{model.TypeMFSCashout}, Key: KeyAccountID, WindowMins: 10},
	"f.cash_max_45m":   {Kind: KindMaxAmount, Types: []model.EventType{model.TypeMFSCashout}, Key: KeyAccountID, WindowMins: 45},
	"f.agents_90m":     {Kind: KindDistinct, Types: []model.EventType{model.TypeMFSCashout}, Key: KeyAccountID, WindowMins: 90, IncludeCurrent: true, Field: FieldAgentID},
	"f.cash_count_60m": {Kind: KindCount, Types: []model.EventType{model.TypeMFSCashout}, Key: KeyCustomerID, WindowMins: 60},

	// Card features by card_id
	"f.card_cnt_5m":    {Kind: KindCount, Types: []model.EventType{model.TypeCardTxn}, Key: KeyCardID, WindowMins: 5},
	"f.card_count_10m": {Kind: KindCount, Types: []model.EventType{model.TypeCardTxn}, Key: KeyCardID, WindowMins: 10},
	"f.card_txn_15m":   {Kind: KindCount, Types: []model.EventType{model.TypeCardTxn}, Key: KeyCardID, WindowMins: 15},
	"f.card_30m":       {Kind: KindCount, Types: []model.EventType{model.TypeCardTxn}, Key: KeyCardID, WindowMins: 30},
	"f.small_card_10m": {Kind: KindCount, Types: []model.EventType{model.TypeCardTxn}, Key: KeyCardID, Filter: FilterAmountLTE100, WindowMins: 10},
	"f.card_max_30m":   {Kind: KindMaxAmount, Types: []model.EventType{model.TypeCardTxn}, Key: KeyCardID, WindowMins: 30},
	"f.card_max_120m":  {Kind: KindMaxAmount, Types: []model.EventType{model.TypeCardTxn}, Key: KeyCardID, WindowMins: 120, IncludeCurrent: true},

	// Counterparty sender fan-in features by counterparty.account_id
	"f.senders_15m":       {Kind: KindDistinct, Types: []model.EventType{model.TypeTransfer}, Key: KeyCounterpartyAccountID, WindowMins: 15, IncludeCurrent: true, Field: FieldAccountID},
	"f.cp_senders_30m":    {Kind: KindDistinct, Types: []model.EventType{model.TypeTransfer}, Key: KeyCounterpartyAccountID, WindowMins: 30, IncludeCurrent: true, Field: FieldAccountID},
	"f.senders_to_cp_60m": {Kind: KindDistinct, Types: []model.EventType{model.TypeTransfer}, Key: KeyCounterpartyAccountID, WindowMins: 60, IncludeCurrent: true, Field: FieldAccountID},
	"f.payers_60m":        {Kind: KindDistinct, Types: []model.EventType{model.TypeTransfer}, Key: KeyCounterpartyAccountID, WindowMins: 60, IncludeCurrent: false, Field: FieldAccountID},

	// Customer login / transfer features by customer.id
	"f.cust_amt_60m":      {Kind: KindSumAmount, Types: []model.EventType{model.TypeTransfer, model.TypeLogin}, Key: KeyCustomerID, WindowMins: 60},
	"f.failed_logins_20m": {Kind: KindCount, Types: []model.EventType{model.TypeLogin}, Key: KeyCustomerID, Filter: FilterLoginFailed, WindowMins: 20},
	"f.failed_logins_30m": {Kind: KindCount, Types: []model.EventType{model.TypeLogin}, Key: KeyCustomerID, Filter: FilterLoginFailed, WindowMins: 30},
	"f.failed_logins_45m": {Kind: KindCount, Types: []model.EventType{model.TypeLogin}, Key: KeyCustomerID, Filter: FilterLoginFailed, WindowMins: 45},
	"f.failed_logins_60m": {Kind: KindCount, Types: []model.EventType{model.TypeLogin}, Key: KeyCustomerID, Filter: FilterLoginFailed, WindowMins: 60},
	"f.failed_25m":        {Kind: KindCount, Types: []model.EventType{model.TypeLogin}, Key: KeyCustomerID, Filter: FilterLoginFailed, WindowMins: 25},
	"f.devices_60m":       {Kind: KindDistinct, Types: []model.EventType{model.TypeLogin}, Key: KeyCustomerID, WindowMins: 60, Field: FieldDeviceID},

	// Device features by device_id
	"f.dev_big_60m":    {Kind: KindCount, Types: []model.EventType{model.TypeTransfer, model.TypeMFSCashout}, Key: KeyDeviceID, Filter: FilterAmountGTE10000, WindowMins: 60},
	"f.dev_fail_30m":   {Kind: KindCount, Types: []model.EventType{model.TypeLogin}, Key: KeyDeviceID, Filter: FilterLoginFailed, WindowMins: 30},
	"f.dev_people_60m": {Kind: KindDistinct, Types: []model.EventType{model.TypeLogin, model.TypeTransfer}, Key: KeyDeviceID, WindowMins: 60, Field: FieldCustomerID},

	// Unbounded minutes-since features
	"f.mins_since_sim_swap":      {Kind: KindMinsSince, Types: []model.EventType{model.TypeSimSwap}, Key: KeyCustomerID},
	"f.mins_since_device_change": {Kind: KindMinsSince, Types: []model.EventType{model.TypeDeviceChange}, Key: KeyCustomerID},
	"f.mins_since_reset":         {Kind: KindMinsSince, Types: []model.EventType{model.TypePasswordReset}, Key: KeyCustomerID},
	"f.mins_since_login":         {Kind: KindMinsSince, Types: []model.EventType{model.TypeLogin}, Key: KeyCustomerID, Filter: FilterLoginSuccess},
	"f.mins_since_fail":          {Kind: KindMinsSince, Types: []model.EventType{model.TypeLogin}, Key: KeyCustomerID, Filter: FilterLoginFailed},
	"f.mins_since_out":           {Kind: KindMinsSince, Types: OutEventTypes, Key: KeyAccountID},

	// Unbounded latest-field features
	"f.last_memo":         {Kind: KindLatestValue, Types: []model.EventType{model.TypeTransfer}, Key: KeyAccountID, Field: FieldMemo},
	"f.last_out_memo":     {Kind: KindLatestValue, Types: []model.EventType{model.TypeTransfer, model.TypeMFSCashout}, Key: KeyAccountID, Field: FieldMemo},
	"f.last_reset_method": {Kind: KindLatestValue, Types: []model.EventType{model.TypePasswordReset}, Key: KeyCustomerID, Field: FieldMethod},
	"f.new_device":        {Kind: KindLatestValue, Types: []model.EventType{model.TypeDeviceChange}, Key: KeyCustomerID, Field: FieldNewDeviceID},
}

func IsEventField(name string) bool {
	return EventFieldSet[name]
}

func IsBuiltInFact(name string) bool {
	return BuiltInFactSet[name]
}

func IsFeature(name string) bool {
	_, ok := FeatureTable[name]
	return ok
}

// IsKnownKeyword reports whether name is defined in the Rule Language §2 keyword table.
func IsKnownKeyword(name string) bool {
	return IsEventField(name) || IsBuiltInFact(name) || IsFeature(name)
}

// IsReportableFact reports whether name belongs in the response `facts` object
// (built-in facts and defined `f.*` features only; never event.* or unknown names).
func IsReportableFact(name string) bool {
	return IsBuiltInFact(name) || IsFeature(name)
}
