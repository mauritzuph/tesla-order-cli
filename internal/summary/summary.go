// Package summary turns a raw order entry ({"order": ..., "details": ...}) into
// a structured summary.
//
// The /tasks response is large and mostly UI text. The useful data is spread
// across "tasks" (the delivery checklist in the Tesla app). Field locations
// differ between accounts and order stages, so every value is looked up in all
// known places, and anything missing is nil.
package summary

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/mauritzuph/tesla-order-cli/internal/locations"
	"github.com/mauritzuph/tesla-order-cli/internal/options"
	"github.com/mauritzuph/tesla-order-cli/internal/ordered"
	"github.com/mauritzuph/tesla-order-cli/internal/vin"
)

var modelNames = map[string]string{
	"m3": "Model 3", "my": "Model Y", "ms": "Model S", "mx": "Model X", "ct": "Cybertruck",
}

var taskNames = map[string]string{
	"deliveryDetails":    "Delivery details",
	"tradeIn":            "Trade-in",
	"financing":          "Financing",
	"registration":       "Registration",
	"scheduling":         "Delivery appointment",
	"carbonCredit":       "Carbon credit",
	"finalPayment":       "Final payment",
	"deliveryAcceptance": "Delivery day",
}

// overland lists, per factory country, the order countries a car usually
// reaches by truck or train. Anything else goes by ship.
var overland = map[string]string{
	"US": "US CA MX",
	"CN": "CN",
	"DE": "AT BE BG CH CZ DE DK EE ES FI FR GB GR HR HU IT LI LT LU LV NL NO PL PT RO RS SE SI SK",
}

// uiKey matches raw paths that are UI text or app layout, not order data.
var uiKey = regexp.MustCompile(`(?i)(^|\.)(strings|copy|card|cta|buttons?|labels?|translations|header|footer|modal|tooltip` +
	`|placeholder|disclaimer|faq|banner|icon|image\w*|\w*Url|\w*Image\w*|\w*CropParams)(\.|$|\[)`)

// Field is one summary value. AlwaysShow fields are displayed even when empty,
// because "not yet" is the information (VIN, delivery window, ...).
type Field struct {
	Key        string
	Label      string
	Value      any
	AlwaysShow bool
}

type Section struct {
	Key    string
	Title  string
	Fields []Field
}

// Money is an amount with currency.
type Money struct {
	Amount   any
	Currency any
}

func (m Money) toMap() ordered.Map {
	return ordered.Map{{Key: "amount", Value: m.Amount}, {Key: "currency", Value: m.Currency}}
}
func (m Money) MarshalJSON() ([]byte, error) { return m.toMap().MarshalJSON() }
func (m Money) MarshalYAML() (any, error)    { return m.toMap().MarshalYAML() }

// Task is one entry of the app's delivery checklist.
type Task struct {
	ID       string `json:"id" yaml:"id"`
	Name     string `json:"name" yaml:"name"`
	Order    any    `json:"order" yaml:"order"`
	Complete any    `json:"complete" yaml:"complete"`
	Enabled  any    `json:"enabled" yaml:"enabled"`
	Required any    `json:"required" yaml:"required"`
	Status   any    `json:"status" yaml:"status"`
	Title    any    `json:"title" yaml:"title"`
	Subtitle any    `json:"subtitle" yaml:"subtitle"`
}

// DataField is one raw value, for --all.
type DataField struct {
	Path  string
	Value any
}

type Summary struct {
	ReferenceNumber string
	Sections        []Section
	Tasks           []Task
	DataFields      []DataField // only with --all
}

// Section returns the section with the given key.
func (s Summary) Section(key string) Section {
	for _, sec := range s.Sections {
		if sec.Key == key {
			return sec
		}
	}
	return Section{}
}

// Value returns a field value, e.g. Value("delivery", "location").
func (s Summary) Value(section, key string) any {
	for _, f := range s.Section(section).Fields {
		if f.Key == key {
			return f.Value
		}
	}
	return nil
}

// Map is the JSON/YAML representation.
func (s Summary) Map() ordered.Map {
	m := ordered.Map{{Key: "reference_number", Value: s.ReferenceNumber}}
	for _, sec := range s.Sections {
		fields := ordered.Map{}
		for _, f := range sec.Fields {
			fields = append(fields, ordered.KV{Key: f.Key, Value: f.Value})
		}
		m = append(m, ordered.KV{Key: sec.Key, Value: fields})
	}
	tasks := s.Tasks
	if tasks == nil {
		tasks = []Task{}
	}
	m = append(m, ordered.KV{Key: "tasks", Value: tasks})
	if s.DataFields != nil {
		fields := ordered.Map{}
		for _, f := range s.DataFields {
			fields = append(fields, ordered.KV{Key: f.Path, Value: f.Value})
		}
		m = append(m, ordered.KV{Key: "data_fields", Value: fields})
	}
	return m
}

// Summarize builds the summary of one order entry.
func Summarize(entry map[string]any) Summary {
	order := asMap(entry["order"])
	details := asMap(entry["details"])
	tasks := asMap(details["tasks"])
	task := func(name string, path ...string) any { return dig(tasks, append([]string{name}, path...)...) }

	// Older/other responses keep these under registration or deliveryDetails.
	orderInfo := asMap(first(task("deliveryDetails", "orderDetails"), task("registration", "orderDetails")))
	legacyPayment := asMap(task("finalPayment", "data"))
	financingDetails := asMap(legacyPayment["financingDetails"])
	financeTerms := asMap(financingDetails["teslaFinanceDetails"])
	var cashPayment map[string]any
	if payments, ok := legacyPayment["paymentDetails"].([]any); ok && len(payments) > 0 {
		cashPayment = asMap(payments[0])
	}
	currency := first(task("finalPayment", "currencyFormat", "currencyCode"), task("tradeIn", "currencyCode"))
	modelCode := first(order["modelCode"], task("scheduling", "modelCode"))

	var odometer any
	if o, ok := orderInfo["vehicleOdometer"]; ok && o != nil {
		odometer = strings.TrimSpace(fmt.Sprintf("%v %v", plain(o), plain(first(orderInfo["vehicleOdometerType"], ""))))
	}
	var optionCodes, optionLabels any
	if s, ok := order["mktOptions"].(string); ok && s != "" {
		var codes []any
		var labels ordered.Map
		for _, c := range strings.Split(s, ",") {
			if c == "" {
				continue
			}
			codes = append(codes, c)
			if l := options.Label(c); l != "" {
				labels = append(labels, ordered.KV{Key: c, Value: l})
			}
		}
		optionCodes = codes
		if labels != nil {
			optionLabels = labels
		}
	}
	var model any
	if code, ok := modelCode.(string); ok {
		if name, ok := modelNames[code]; ok {
			model = name
		}
	}
	model = first(task("deliveryAcceptance", "model"), model)

	vinValue := first(order["vin"], orderInfo["vin"])
	var factory, modelYear, steering, serial, transport any
	if s, ok := vinValue.(string); ok {
		if info, ok := vin.Decode(s); ok {
			factory, steering, serial = nonEmpty(info.Factory), nonEmpty(info.Steering), nonEmpty(info.Serial)
			if info.ModelYear != 0 {
				modelYear = info.ModelYear
			}
			transport = likelyTransport(info.FactoryCountry, order["countryCode"])
		}
	}

	// routing_location stays the raw ID, so the timeline doesn't see a change
	// when a name becomes known.
	var routingName, routingAddress, routingPhone any
	if l, ok := locations.Lookup(orderInfo["vehicleRoutingLocation"]); ok {
		routingName, routingAddress, routingPhone = nonEmpty(l.Name), nonEmpty(l.Address), nonEmpty(l.Phone)
	}

	// The address starts with the location name, which has its own field.
	location := first(task("scheduling", "deliveryAddressTitle"), task("deliveryAcceptance", "location"))
	address := first(task("scheduling", "deliveryAddressString"))
	if a, ok := address.(string); ok {
		if name, rest, found := strings.Cut(a, "\n"); found && name == location {
			address = nonEmpty(strings.TrimSpace(rest))
		}
	}

	ref, _ := order["referenceNumber"].(string)
	return Summary{
		ReferenceNumber: ref,
		Sections: []Section{
			{Key: "order", Title: "Order", Fields: []Field{
				{Key: "model", Label: "Model", Value: model},
				{Key: "model_code", Label: "Model code", Value: modelCode},
				{Key: "status", Label: "Status", Value: order["orderStatus"], AlwaysShow: true},
				{Key: "substatus", Label: "Substatus", Value: order["orderSubstatus"]},
				{Key: "vin", Label: "VIN", Value: vinValue, AlwaysShow: true},
				{Key: "factory", Label: "Factory", Value: factory},
				{Key: "model_year", Label: "Model year", Value: modelYear},
				{Key: "steering", Label: "Steering", Value: steering},
				{Key: "serial_number", Label: "Serial number", Value: serial},
				{Key: "order_placed", Label: "Order placed", Value: first(task("tradeIn", "orderPlacedDate"), orderInfo["orderPlacedDate"])},
				{Key: "reservation_date", Label: "Reserved", Value: orderInfo["reservationDate"]},
				{Key: "order_booked_date", Label: "Booked", Value: orderInfo["orderBookedDate"]},
				{Key: "country", Label: "Country", Value: order["countryCode"]},
				{Key: "used", Label: "Used vehicle", Value: order["isUsed"]},
				{Key: "business_order", Label: "Business order", Value: order["isB2b"]},
				{Key: "options", Label: "Options", Value: optionLabels},
				{Key: "option_codes", Label: "Option codes", Value: optionCodes},
			}},
			{Key: "delivery", Title: "Delivery", Fields: []Field{
				{Key: "type", Label: "Type", Value: first(task("scheduling", "deliveryType"), task("deliveryAcceptance", "deliveryType"))},
				{Key: "location", Label: "Location", Value: location},
				{Key: "address", Label: "Address", Value: address},
				{Key: "pickup_zip_code", Label: "Pickup ZIP code", Value: task("deliveryDetails", "pickUpZipCode")},
				{Key: "window", Label: "Delivery window", Value: task("scheduling", "deliveryWindowDisplay"), AlwaysShow: true},
				// The scheduling strings are app text with the address appended,
				// so the ISO date comes first and only their first line is used.
				{Key: "appointment", Label: "Appointment", Value: first(
					task("deliveryAcceptance", "appointmentDate"),
					firstLine(task("scheduling", "deliveryAppointmentDate")),
					firstLine(task("scheduling", "apptDateTimeAddressStr")),
				), AlwaysShow: true},
				{Key: "appointment_status", Label: "Appointment status", Value: first(task("scheduling", "appointmentStatusName"))},
				{Key: "self_scheduling_available", Label: "Self-scheduling", Value: task("scheduling", "isSelfSchedulingAvailable")},
				{Key: "self_scheduling_url", Label: "Self-scheduling link", Value: first(task("scheduling", "selfSchedulingUrl"))},
				{Key: "vehicle_ready", Label: "Vehicle ready", Value: task("deliveryAcceptance", "vehicleIsReady")},
				{Key: "ready_to_accept", Label: "Ready to accept", Value: task("scheduling", "readyToAccept")},
				{Key: "vehicle_located_at", Label: "Vehicle located", Value: task("deliveryAcceptance", "vehicleLocatedTimestamp")},
				{Key: "more_than_two_weeks_away", Label: "More than 2 weeks away", Value: task("scheduling", "isMoreThanTwoWeeks")},
				{Key: "title_status", Label: "Title status", Value: task("scheduling", "vehicleTitleStatus")},
				{Key: "eta_to_delivery_center", Label: "ETA to delivery center", Value: legacyPayment["etaToDeliveryCenter"]},
				{Key: "likely_transport", Label: "Likely transport", Value: transport},
				{Key: "routing_location", Label: "Routing location", Value: orderInfo["vehicleRoutingLocation"]},
				{Key: "routing_location_name", Label: "Routing location name", Value: routingName},
				{Key: "routing_location_address", Label: "Routing location address", Value: routingAddress},
				{Key: "routing_location_phone", Label: "Routing location phone", Value: routingPhone},
				{Key: "odometer", Label: "Odometer", Value: odometer},
			}},
			{Key: "payment", Title: "Payment", Fields: []Field{
				{Key: "status", Label: "Status", Value: task("finalPayment", "status"), AlwaysShow: true},
				{Key: "amount_due", Label: "Amount due", Value: money(task("finalPayment", "amountDue"), currency)},
				{Key: "amount_sent", Label: "Amount sent", Value: money(task("finalPayment", "amountSent"), currency)},
				{Key: "financing_type", Label: "Financing type", Value: task("registration", "orderType")},
				{Key: "financing_status", Label: "Financing", Value: first(task("financing", "card", "title"), task("financing", "status"))},
				{Key: "credit_application", Label: "Credit application", Value: task("registration", "alertStatuses", "orderType")},
				{Key: "finance_product", Label: "Finance product", Value: financingDetails["financialProductType"]},
				{Key: "finance_partner", Label: "Finance partner", Value: first(task("agreements", "teslaFinanceDetails", "partnerName"), financeTerms["financePartnerName"])},
				{Key: "monthly_payment", Label: "Monthly payment", Value: money(financeTerms["monthlyPayment"], currency)},
				{Key: "term_months", Label: "Term (months)", Value: financeTerms["termsInMonths"]},
				{Key: "interest_rate", Label: "Interest rate", Value: financeTerms["interestRate"]},
				{Key: "mileage_per_year", Label: "Mileage per year", Value: financeTerms["mileage"]},
				{Key: "approved_amount", Label: "Approved amount", Value: money(financeTerms["approvedLoanAmount"], currency)},
				{Key: "financed_amount", Label: "Financed amount", Value: money(legacyPayment["amountDueFinancier"], currency)},
				{Key: "amount_paid", Label: "Amount paid", Value: money(cashPayment["amountPaid"], currency)},
				{Key: "payment_method", Label: "Payment method", Value: cashPayment["paymentType"]},
				{Key: "account_balance", Label: "Account balance", Value: money(legacyPayment["accountBalance"], currency)},
				{Key: "trade_in", Label: "Trade-in", Value: task("tradeIn", "tradeInIntent")},
				{Key: "trade_in_status", Label: "Trade-in status", Value: task("tradeIn", "status")},
			}},
			{Key: "registration", Title: "Registration", Fields: []Field{
				{Key: "customer_type", Label: "Customer type", Value: first(task("registration", "customerType"), task("deliveryDetails", "customerType"))},
				{Key: "current_step", Label: "Current step", Value: task("registration", "currentStep")},
				{Key: "status", Label: "Status", Value: task("registration", "status"), AlwaysShow: true},
				{Key: "expected_registration_date", Label: "Expected registration", Value: task("registration", "expectedRegDate")},
				{Key: "status_flags", Label: "Status flags", Value: task("registration", "alertStatuses")},
			}},
		},
		Tasks: buildTasks(tasks),
	}
}

func buildTasks(tasks map[string]any) []Task {
	var out []Task
	for id, raw := range tasks {
		data, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		card := asMap(data["card"])
		name := taskNames[id]
		if name == "" {
			name = Humanize(id)
		}
		out = append(out, Task{
			ID: id, Name: name, Order: data["order"], Complete: data["complete"],
			Enabled: data["enabled"], Required: data["required"], Status: data["status"],
			Title: card["title"], Subtitle: card["subtitle"],
		})
	}
	// App order; tasks without an order go last.
	sort.Slice(out, func(i, j int) bool {
		oi, iok := out[i].Order.(float64)
		oj, jok := out[j].Order.(float64)
		if iok != jok {
			return iok
		}
		if oi != oj {
			return oi < oj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// IsUIText reports whether a raw path is UI text or app layout, not order data.
func IsUIText(path string) bool { return uiKey.MatchString(path) }

// DataFields lists every non-empty raw value except UI text, sorted by path.
func DataFields(entry map[string]any) []DataField {
	out := []DataField{}
	var walk func(v any, path string)
	walk = func(v any, path string) {
		if path != "" && IsUIText(path) {
			return
		}
		if strings.HasPrefix(path, "details.strings") || strings.HasPrefix(path, "details.state") {
			return
		}
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				child := k
				if path != "" {
					child = path + "." + k
				}
				walk(x[k], child)
			}
		case []any:
			nested := false
			for _, e := range x {
				switch e.(type) {
				case map[string]any, []any:
					nested = true
				}
			}
			if !nested {
				if len(x) > 0 {
					out = append(out, DataField{path, x})
				}
				return
			}
			for i, e := range x {
				walk(e, fmt.Sprintf("%s[%d]", path, i))
			}
		default:
			if !empty(x) {
				out = append(out, DataField{path, x})
			}
		}
	}
	walk(entry, "")
	return out
}

// Humanize turns "newTaskName" into "New task name".
func Humanize(key string) string {
	var b strings.Builder
	for i, r := range key {
		switch {
		case r == '_':
			b.WriteRune(' ')
		case i > 0 && unicode.IsUpper(r):
			b.WriteRune(' ')
			b.WriteRune(unicode.ToLower(r))
		case i == 0:
			b.WriteRune(unicode.ToUpper(r))
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// likelyTransport guesses how the car gets from the factory to the order
// country; nil when either is unknown.
func likelyTransport(factoryCountry string, orderCountry any) any {
	country, _ := orderCountry.(string)
	countries, ok := overland[factoryCountry]
	if !ok || len(country) != 2 {
		return nil
	}
	if strings.Contains(" "+countries+" ", " "+strings.ToUpper(country)+" ") {
		return "Truck or train"
	}
	return "Ship (" + factoryCountry + " → " + strings.ToUpper(country) + ")"
}

// nonEmpty turns "" into nil, so the field counts as missing.
func nonEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// firstLine returns the first non-blank line of a string, or nil.
func firstLine(v any) any {
	s, _ := v.(string)
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return nil
}

func money(amount, currency any) any {
	if amount == nil {
		return nil
	}
	return Money{Amount: amount, Currency: currency}
}

func dig(v any, path ...string) any {
	for _, k := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// first returns the first value that is not nil or empty.
func first(values ...any) any {
	for _, v := range values {
		if !empty(v) {
			return v
		}
	}
	return nil
}

func empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// plain prints JSON numbers without exponent/decimals where possible.
func plain(v any) string {
	if f, ok := v.(float64); ok {
		return fmt.Sprintf("%v", trimFloat(f))
	}
	return fmt.Sprint(v)
}

func trimFloat(f float64) any {
	if f == float64(int64(f)) {
		return int64(f)
	}
	return f
}
