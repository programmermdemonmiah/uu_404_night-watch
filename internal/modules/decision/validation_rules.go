package decision

import "nightwatch/internal/model"

// FieldKind enumerates supported data-driven field validation types.
type FieldKind uint8

const (
	FieldString FieldKind = iota + 1
	FieldOptionalNullableString
	FieldIntAny
	FieldIntMin0
	FieldIntMin1
	FieldBool
	FieldEnum
	FieldTimestamp
	FieldRequiredKeyNullableDate
	FieldObject
	FieldArray
)

// FieldRule defines one field's validation constraint as data.
type FieldRule struct {
	Key      string
	Kind     FieldKind
	Enums    map[string]bool
	Children []FieldRule // nested object schema or array element object schema
}

var (
	ValidEventTypes = map[string]model.EventType{
		string(model.TypeSessionStart):   model.TypeSessionStart,
		string(model.TypeRulesUpdate):    model.TypeRulesUpdate,
		string(model.TypeSessionEnd):     model.TypeSessionEnd,
		string(model.TypeAnalystVerdict): model.TypeAnalystVerdict,
		string(model.TypeLogin):          model.TypeLogin,
		string(model.TypeDeviceChange):   model.TypeDeviceChange,
		string(model.TypeSimSwap):        model.TypeSimSwap,
		string(model.TypePasswordReset):  model.TypePasswordReset,
		string(model.TypeBeneficiaryAdd): model.TypeBeneficiaryAdd,
		string(model.TypeTransfer):       model.TypeTransfer,
		string(model.TypeMFSCashout):     model.TypeMFSCashout,
		string(model.TypeCardTxn):        model.TypeCardTxn,
		string(model.TypeBillPay):        model.TypeBillPay,
		string(model.TypeSalaryCredit):   model.TypeSalaryCredit,
		string(model.TypeRemittanceIn):   model.TypeRemittanceIn,
	}

	ValidSegments = map[string]bool{
		"STUDENT":      true,
		"SALARIED":     true,
		"BUSINESS":     true,
		"ELDERLY":      true,
		"EXPAT_FAMILY": true,
		"GENERAL":      true,
	}

	ValidAgeBands = map[string]bool{
		"18-25": true,
		"26-35": true,
		"36-45": true,
		"46-59": true,
		"60+":   true,
	}

	ValidRails = map[string]bool{
		"NPSB":     true,
		"BEFTN":    true,
		"RTGS":     true,
		"INTERNAL": true,
	}

	ValidEntryModes = map[string]bool{
		"ONLINE": true,
		"POS":    true,
	}

	ValidVerdicts = map[string]bool{
		"FRAUD": true,
		"LEGIT": true,
	}

	ValidRuleDecisions = map[string]bool{
		"APPROVE": true,
		"HOLD":    true,
		"DECLINE": true,
	}

	ValidRuleReasons = map[string]bool{
		"ACCOUNT_TAKEOVER":        true,
		"MULE_ACTIVITY":           true,
		"SOCIAL_ENGINEERING_SCAM": true,
		"CARD_TESTING":            true,
		"DORMANT_REACTIVATION":    true,
		"NONE":                    true,
	}
)

// EnvelopeRules defines required fields on every event besides `type` (checked in step 2).
var EnvelopeRules = []FieldRule{
	{Key: "session_id", Kind: FieldString},
	{Key: "seq", Kind: FieldIntMin1},
	{Key: "ts", Kind: FieldTimestamp},
	{Key: "received_at", Kind: FieldTimestamp},
}

var CustomerSchema = []FieldRule{
	{Key: "id", Kind: FieldString},
	{Key: "segment", Kind: FieldEnum, Enums: ValidSegments},
	{Key: "age_band", Kind: FieldEnum, Enums: ValidAgeBands},
	{Key: "account_age_days", Kind: FieldIntMin0},
	{Key: "last_active_days", Kind: FieldIntMin0},
	{Key: "avg_monthly_out", Kind: FieldIntMin0},
	{Key: "home_geo", Kind: FieldString},
}

var BeneficiarySchema = []FieldRule{
	{Key: "account_id", Kind: FieldString},
	{Key: "bank", Kind: FieldString},
	{Key: "name", Kind: FieldString},
}

var CounterpartySchema = []FieldRule{
	{Key: "account_id", Kind: FieldString},
	{Key: "bank", Kind: FieldString},
	{Key: "name", Kind: FieldString},
	{Key: "first_seen", Kind: FieldRequiredKeyNullableDate},
}

var MerchantSchema = []FieldRule{
	{Key: "id", Kind: FieldString},
	{Key: "category", Kind: FieldString},
	{Key: "country", Kind: FieldString},
}

var RulesetSchema = []FieldRule{
	{Key: "version", Kind: FieldString},
	{Key: "default", Kind: FieldObject, Children: []FieldRule{
		{Key: "decision", Kind: FieldEnum, Enums: ValidRuleDecisions},
		{Key: "reason", Kind: FieldEnum, Enums: ValidRuleReasons},
	}},
	{Key: "rules", Kind: FieldArray, Children: []FieldRule{
		{Key: "id", Kind: FieldString},
		{Key: "priority", Kind: FieldIntAny},
		{Key: "enabled", Kind: FieldBool},
		{Key: "text", Kind: FieldString},
	}},
}

var SessionConfigSchema = []FieldRule{
	{Key: "night_start", Kind: FieldTimestamp},
	{Key: "night_end", Kind: FieldTimestamp},
	{Key: "hold_capacity_per_hour", Kind: FieldIntMin0},
	{Key: "gap_timeout_ms", Kind: FieldIntMin0},
	{Key: "accounts", Kind: FieldArray, Children: []FieldRule{
		{Key: "account_id", Kind: FieldString},
		{Key: "customer_id", Kind: FieldString},
		{Key: "balance", Kind: FieldIntMin0},
	}},
	{Key: "rules", Kind: FieldObject, Children: RulesetSchema},
}

// EventTypeRules defines the exact per-event-type schema as pure data.
var EventTypeRules = map[model.EventType][]FieldRule{
	model.TypeSessionStart: {
		{Key: "config", Kind: FieldObject, Children: SessionConfigSchema},
	},
	model.TypeRulesUpdate: {
		{Key: "rules", Kind: FieldObject, Children: RulesetSchema},
	},
	model.TypeSessionEnd: {},
	model.TypeAnalystVerdict: {
		{Key: "ref_seq", Kind: FieldIntMin1},
		{Key: "verdict", Kind: FieldEnum, Enums: ValidVerdicts},
	},
	model.TypeLogin: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "device_id", Kind: FieldString},
		{Key: "geo", Kind: FieldString},
		{Key: "success", Kind: FieldBool},
	},
	model.TypeDeviceChange: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "old_device_id", Kind: FieldString},
		{Key: "new_device_id", Kind: FieldString},
	},
	model.TypeSimSwap: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
	},
	model.TypePasswordReset: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "device_id", Kind: FieldString},
		{Key: "method", Kind: FieldString},
	},
	model.TypeBeneficiaryAdd: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "beneficiary", Kind: FieldObject, Children: BeneficiarySchema},
	},
	model.TypeTransfer: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "account_id", Kind: FieldString},
		{Key: "amount", Kind: FieldIntMin1},
		{Key: "rail", Kind: FieldEnum, Enums: ValidRails},
		{Key: "device_id", Kind: FieldString},
		{Key: "geo", Kind: FieldString},
		{Key: "counterparty", Kind: FieldObject, Children: CounterpartySchema},
		{Key: "memo", Kind: FieldOptionalNullableString},
	},
	model.TypeMFSCashout: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "account_id", Kind: FieldString},
		{Key: "amount", Kind: FieldIntMin1},
		{Key: "agent_id", Kind: FieldString},
		{Key: "geo", Kind: FieldString},
		{Key: "memo", Kind: FieldOptionalNullableString},
	},
	model.TypeCardTxn: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "account_id", Kind: FieldString},
		{Key: "amount", Kind: FieldIntMin1},
		{Key: "card_id", Kind: FieldString},
		{Key: "merchant", Kind: FieldObject, Children: MerchantSchema},
		{Key: "entry_mode", Kind: FieldEnum, Enums: ValidEntryModes},
	},
	model.TypeBillPay: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "account_id", Kind: FieldString},
		{Key: "amount", Kind: FieldIntMin1},
		{Key: "biller_category", Kind: FieldString},
	},
	model.TypeSalaryCredit: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "account_id", Kind: FieldString},
		{Key: "amount", Kind: FieldIntMin1},
		{Key: "source", Kind: FieldString},
	},
	model.TypeRemittanceIn: {
		{Key: "customer", Kind: FieldObject, Children: CustomerSchema},
		{Key: "account_id", Kind: FieldString},
		{Key: "amount", Kind: FieldIntMin1},
		{Key: "source_country", Kind: FieldString},
	},
}
