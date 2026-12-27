package hotel

// The accounts a hotel starts with (T164), beside the ones that daily work
// fills by itself (chart, in books.go). They are here so an accountant can
// enter opening balances, equipment, loans and owner's money on the first
// day. A hotel can rename or switch off any of them and add its own.
//
// An account's key never changes, so past entries never depend on a name.
// Expense accounts use the key of the expense category with the same name:
// a journal to "Salaries" and an expense recorded as Salaries meet in one
// account.

// More kinds of account (see books.go for the first five).
const (
	AccFixed        = "fixed"         // land, buildings, equipment
	AccLoan         = "loan"          // owed for more than a year
	AccEquity       = "equity"        // the owner's money
	AccCost         = "cost"          // what sales cost directly
	AccOtherIncome  = "other_income"  // not from guests
	AccOtherExpense = "other_expense" // interest and the like
)

// accSide says where each kind of account belongs.
var accTypes = map[string]bool{AccMoney: true, AccAsset: true, AccFixed: true, AccLiability: true, AccLoan: true, AccEquity: true,
	AccIncome: true, AccCost: true, AccExpense: true, AccOtherIncome: true, AccOtherExpense: true}

// earns says whether an account counts towards profit; the others are on the
// balance sheet.
func earns(typ string) bool {
	switch typ {
	case AccIncome, AccCost, AccExpense, AccOtherIncome, AccOtherExpense:
		return true
	}
	return false
}

// Keys the statements need by name.
const (
	keyRetained  = "std:retained"
	keyIncomeTax = "std:incometax"
)

// clearing accounts hold guests' money on its way to the bank.
var clearing = map[string]bool{"pos": true, "paystack": true, "other": true}

type stdAccount struct{ key, code, name, typ, use string }

var stdAccounts = []stdAccount{
	{"std:restcash", "1050", "Restaurant Cash", AccMoney, "Cash kept in the restaurant"},
	{"std:barcash", "1051", "Bar Cash", AccMoney, "Cash kept at the bar"},
	{"std:petty", "1055", "Petty Cash", AccMoney, "Cash kept for small purchases"},
	{"std:safe", "1060", "Cash in Safe", AccMoney, "Cash moved from the desk to the safe"},
	{"std:bank2", "1070", "Second Bank Account", AccMoney, "Another account of the hotel"},
	{"std:savings", "1071", "Savings Account", AccMoney, "Money put aside"},
	{"std:transit", "1080", "Cash on its Way to the Bank", AccMoney, "Taken out of the safe, not yet on the bank statement"},

	{"std:corporate", "1210", "Companies Owing", AccAsset, "Bills companies will pay later"},
	{"std:government", "1211", "Government Offices Owing", AccAsset, "Bills government offices will pay later"},
	{"std:agents", "1215", "Travel Agents Owing", AccAsset, "Stays agents will pay for later"},
	{"std:staffadvance", "1220", "Staff Advances", AccAsset, "Salary paid ahead to staff"},
	{"std:staffloan", "1225", "Staff Loans", AccAsset, "Lent to staff"},
	{"std:debtors", "1230", "Other People Owing", AccAsset, "Money owed that isn't from a guest"},
	{"std:inputvat", "1240", "VAT Paid on Purchases", AccAsset, "Only what your accountant says can be claimed back"},
	{"std:whtcredit", "1245", "Withholding Tax Credits", AccAsset, "Tax customers kept back and paid for you"},
	{"std:doubtful", "1290", "Allowance for Bad Debts", AccAsset, "Debts that may never be paid (takes away from what is owed)"},
	{"std:food", "1300", "Food Stock", AccAsset, "Food in the store and kitchen"},
	{"std:drinks", "1310", "Drinks Stock", AccAsset, "Drinks in the store and bar"},
	{"std:hkstock", "1320", "Housekeeping Stock", AccAsset, "Soap, tissue, cleaning materials"},
	{"std:parts", "1330", "Maintenance Stock", AccAsset, "Bulbs, taps, spare parts"},
	{"std:fuelstock", "1340", "Diesel and Fuel Stock", AccAsset, "Fuel in the tank"},
	{"std:linen", "1350", "Linen and Uniforms", AccAsset, "Sheets, towels, uniforms in use or in store"},
	{"std:rentahead", "1400", "Rent Paid Ahead", AccAsset, "Rent for months still to come"},
	{"std:insahead", "1410", "Insurance Paid Ahead", AccAsset, "Cover for months still to come"},
	{"std:prepaid", "1420", "Other Costs Paid Ahead", AccAsset, "Subscriptions and permits for months still to come"},
	{"std:supplierahead", "1430", "Deposits with Suppliers", AccAsset, "Paid before the goods came"},
	{"std:refundable", "1440", "Refundable Deposits", AccAsset, "Caution fees the hotel will get back"},

	{"std:land", "1500", "Land", AccFixed, "What the land cost"},
	{"std:building", "1510", "Hotel Buildings", AccFixed, "What the buildings cost"},
	{"std:furniture", "1520", "Furniture and Fittings", AccFixed, "Beds, wardrobes, chairs, curtains"},
	{"std:generator", "1530", "Generators", AccFixed, "What the generators cost"},
	{"std:solar", "1535", "Solar and Batteries", AccFixed, "Panels, inverters, batteries"},
	{"std:aircon", "1540", "Air Conditioners", AccFixed, "What the air conditioners cost"},
	{"std:computers", "1550", "Computers and Electronics", AccFixed, "Computers, printers, televisions, CCTV"},
	{"std:kitchen", "1560", "Kitchen Equipment", AccFixed, "Cookers, freezers, cold room"},
	{"std:laundryeq", "1565", "Laundry Equipment", AccFixed, "Washing machines, dryers, irons"},
	{"std:vehicles", "1570", "Hotel Vehicles", AccFixed, "Cars, buses, motorcycles"},
	{"std:water", "1575", "Borehole and Water System", AccFixed, "Borehole, tanks, treatment"},
	{"std:roomcontrol", "1580", "Room Power Controls", AccFixed, "Smart breakers and switches"},
	{"std:poolgym", "1585", "Pool and Gym Equipment", AccFixed, "Pumps, gym machines"},
	{"std:wip", "1589", "Building Work in Progress", AccFixed, "Work not finished yet"},
	{"std:dep:building", "1590", "Depreciation to Date - Buildings", AccFixed, "Value used up so far (takes away from cost)"},
	{"std:dep:furniture", "1591", "Depreciation to Date - Furniture", AccFixed, "Value used up so far (takes away from cost)"},
	{"std:dep:power", "1592", "Depreciation to Date - Generators and Solar", AccFixed, "Value used up so far (takes away from cost)"},
	{"std:dep:aircon", "1593", "Depreciation to Date - Air Conditioners", AccFixed, "Value used up so far (takes away from cost)"},
	{"std:dep:computers", "1594", "Depreciation to Date - Electronics", AccFixed, "Value used up so far (takes away from cost)"},
	{"std:dep:kitchen", "1595", "Depreciation to Date - Kitchen and Laundry", AccFixed, "Value used up so far (takes away from cost)"},
	{"std:dep:vehicles", "1596", "Depreciation to Date - Vehicles", AccFixed, "Value used up so far (takes away from cost)"},
	{"std:dep:other", "1597", "Depreciation to Date - Other", AccFixed, "Value used up so far (takes away from cost)"},

	{"std:suppliers", "2000", "Suppliers", AccLiability, "Goods and services received, not yet paid for"},
	{"std:eventdeposit", "2050", "Event Deposits Held", AccLiability, "Paid ahead for halls and events"},
	{"std:security", "2055", "Security Deposits Held", AccLiability, "To give back if nothing is damaged"},
	{"std:refunds", "2060", "Refunds Owed", AccLiability, "Agreed, not yet paid"},
	{"std:accrued", "2100", "Expenses Owed", AccLiability, "Used, but no bill paid yet"},
	{"std:powerowed", "2110", "Electricity Owed", AccLiability, "Used, but not yet paid"},
	{"std:wagesowed", "2120", "Salaries Owed", AccLiability, "Earned by staff, not yet paid"},
	{"std:paye", "2130", "PAYE to Pay Over", AccLiability, "Income tax kept back from salaries"},
	{"std:pension", "2140", "Pension to Pay Over", AccLiability, "Staff and employer pension"},
	{"std:nhf", "2150", "Housing Fund to Pay Over", AccLiability, "Kept back from salaries, where it applies"},
	{"std:wht", "2160", "Withholding Tax to Pay Over", AccLiability, "Kept back from suppliers"},
	{"std:citowed", "2170", "Company Income Tax Owed", AccLiability, "Worked out by your accountant"},
	{"std:levies", "2180", "Other Levies Owed", AccLiability, "State and local levies"},
	{"std:interestowed", "2185", "Interest Owed", AccLiability, "On loans, not yet paid"},
	{"std:overdraft", "2190", "Bank Overdraft", AccLiability, "Owed to the bank on the current account"},
	{"std:shortloan", "2300", "Short Loans", AccLiability, "To pay back within a year"},
	{"std:otherowed", "2390", "Other Amounts Owed", AccLiability, "Anything else to pay within a year"},
	{"std:bankloan", "2500", "Bank Loans", AccLoan, "Paid back over more than a year"},
	{"std:ownerloan", "2510", "Loans from the Owner", AccLoan, "Lent by the owner, to be paid back"},
	{"std:eqfinance", "2520", "Equipment Finance", AccLoan, "Generators or vehicles paid for over time"},

	{"std:capital", "3000", "Owner's Capital", AccEquity, "What the owner put in to start"},
	{"std:addcapital", "3010", "More Money from the Owner", AccEquity, "Put in later"},
	{"std:drawings", "3050", "Owner's Drawings", AccEquity, "Taken out by the owner (takes away)"},
	{"std:dividends", "3060", "Dividends", AccEquity, "Paid to shareholders (takes away)"},
	{keyRetained, "3100", "Profit from Earlier Years", AccEquity, "Also called retained earnings"},
	{"std:equityadj", "3110", "Changes Approved by the Accountant", AccEquity, "Corrections to earlier years"},

	{"std:latecheckout", "4500", "Late Check-out Income", AccIncome, "Late check-out fees"},
	{"std:earlycheckin", "4505", "Early Check-in Income", AccIncome, "Early check-in fees"},
	{"std:laundryinc", "4510", "Laundry Income", AccIncome, "Guests' laundry"},
	{"std:roomservice", "4520", "Room Service Income", AccIncome, "Room service fees"},
	{"std:halls", "4530", "Halls and Conferences", AccIncome, "Hall and meeting room hire"},
	{"std:events", "4535", "Events", AccIncome, "Weddings, parties, decoration"},
	{"std:pool", "4540", "Swimming Pool", AccIncome, "Pool tickets and hire"},
	{"std:gym", "4545", "Gym", AccIncome, "Gym tickets and membership"},
	{"std:spa", "4550", "Spa and Salon", AccIncome, "Massage, barbing, hair"},
	{"std:parking", "4555", "Parking", AccIncome, "Parking fees"},
	{"std:airport", "4560", "Airport Transfers", AccIncome, "Pick-up and drop-off"},
	{"std:carhire", "4565", "Car Hire", AccIncome, "Cars with or without a driver"},
	{"std:shop", "4570", "Shop Sales", AccIncome, "Sold in the hotel shop"},
	{"std:tenants", "4580", "Rent from Tenants", AccIncome, "Shops and offices let out"},
	{"std:otherinc", "4590", "Other Hotel Services", AccIncome, "Any other service to guests"},

	{"std:foodused", "5000", "Food Used", AccCost, "Food cooked and sold"},
	{"std:alcohol", "5010", "Beer, Wine and Spirits Used", AccCost, "Alcohol sold"},
	{"std:soft", "5020", "Soft Drinks and Water Used", AccCost, "Other drinks sold"},
	{"std:gas", "5030", "Cooking Gas", AccCost, "Used by the kitchen"},
	{"std:packaging", "5040", "Packaging", AccCost, "Takeaway packs, cups, bags"},
	{"std:losses", "5050", "Stock Lost or Spoiled", AccCost, "Expired, spoiled or missing"},
	{"std:breakages", "5060", "Breakages", AccCost, "Glasses, plates, bottles"},
	{"std:freebies", "5070", "Food and Drinks Given Free", AccCost, "Complimentary items, at cost"},
	{"std:roomsupplies", "5110", "Guest Room Supplies", AccCost, "Soap, water, tissue put in rooms"},
	{"std:agentfees", "5120", "Booking Commission", AccCost, "Paid to agents and booking sites"},

	{"exp:salaries", "6100", "Salaries", AccExpense, "Staff salaries and wages"},
	{"exp:overtime and allowances", "6105", "Overtime and Allowances", AccExpense, "On top of salaries"},
	{"exp:staff bonuses", "6110", "Staff Bonuses", AccExpense, "Bonuses and thirteenth month"},
	{"exp:employer pension", "6115", "Employer Pension", AccExpense, "The hotel's own share"},
	{"exp:staff meals", "6120", "Staff Meals", AccExpense, "Food for staff on duty"},
	{"exp:staff training", "6125", "Staff Training", AccExpense, "Courses and trainers"},
	{"exp:electricity", "6200", "Electricity", AccExpense, "Paid to the electricity company"},
	{"exp:diesel", "6205", "Diesel", AccExpense, "For the generator"},
	{"exp:water", "6210", "Water", AccExpense, "Water bills and tankers"},
	{"exp:internet", "6215", "Internet", AccExpense, "Data and Wi-Fi"},
	{"exp:telephone", "6220", "Telephone", AccExpense, "Calls and airtime"},
	{"exp:cable tv", "6225", "Cable TV", AccExpense, "Television subscriptions"},
	{"exp:waste", "6230", "Waste", AccExpense, "Refuse and sewage"},
	{"exp:repairs", "6300", "Repairs", AccExpense, "Fixing what is broken"},
	{"exp:generator servicing", "6305", "Generator Servicing", AccExpense, "Oil, filters, mechanics"},
	{"exp:cleaning", "6320", "Cleaning", AccExpense, "Cleaners and materials"},
	{"exp:laundry", "6325", "Laundry", AccExpense, "Sheets and towels"},
	{"exp:supplies", "6330", "Supplies", AccExpense, "Things used up around the hotel"},
	{"exp:fumigation", "6335", "Fumigation", AccExpense, "Pest control"},
	{"exp:security", "6340", "Security", AccExpense, "Guards and police"},
	{"exp:food and drinks", "6350", "Food and Drinks", AccExpense, "Bought for the kitchen and bar"},
	{"exp:rent", "6400", "Rent", AccExpense, "For the building or land"},
	{"exp:insurance", "6405", "Insurance", AccExpense, "Fire, theft, vehicles"},
	{"exp:software", "6410", "Software", AccExpense, "Subscriptions, this system too"},
	{"exp:office supplies", "6415", "Office Supplies", AccExpense, "Paper, ink, pens"},
	{"exp:professional fees", "6420", "Professional Fees", AccExpense, "Accountant, lawyer, consultant"},
	{"exp:licences and permits", "6430", "Licences and Permits", AccExpense, "Renewals and inspections"},
	{"exp:taxes and levies", "6435", "Taxes and Levies", AccExpense, "Business levies, not the VAT guests paid"},
	{"exp:marketing", "6440", "Marketing", AccExpense, "Adverts, printing, photos"},
	{"exp:transport", "6450", "Transport", AccExpense, "Fares, fuel for vehicles"},
	{"exp:donations", "6455", "Donations", AccExpense, "Gifts and community"},
	{"exp:bank charges", "6460", "Bank Charges", AccExpense, "Transfer fees, stamp duty, account fees"},
	{"exp:payment charges", "6465", "Payment Charges", AccExpense, "Kept by Paystack or the card company"},
	{"exp:bad debts", "6470", "Bad Debts", AccExpense, "Money that will never be paid"},
	{"exp:depreciation", "6480", "Depreciation", AccExpense, "Value of buildings and equipment used up"},
	{"exp:other", "6490", "Other", AccExpense, "Anything else"},

	{"std:interestin", "7000", "Interest Received", AccOtherIncome, "From the bank"},
	{"std:sundry", "7010", "Other Income", AccOtherIncome, "Not from running the hotel"},
	{"std:gain", "7020", "Gain on Equipment Sold", AccOtherIncome, "Sold for more than its value in the books"},
	{"std:claims", "7030", "Insurance Claims", AccOtherIncome, "Paid by the insurer"},
	{"std:interestout", "7500", "Loan Interest", AccOtherExpense, "Paid or owed on loans"},
	{"std:loss", "7510", "Loss on Equipment Sold", AccOtherExpense, "Sold for less than its value in the books"},
	{"std:fines", "7520", "Fines and Penalties", AccOtherExpense, "Paid to government or others"},
	{keyIncomeTax, "7900", "Company Income Tax", AccOtherExpense, "Worked out by your accountant"},
}

var stdByKey = func() map[string]stdAccount {
	m := map[string]stdAccount{}
	for _, s := range stdAccounts {
		m[s.key] = s
	}
	return m
}()

func (s stdAccount) account() LedgerAccount {
	return LedgerAccount{Key: s.key, Code: s.code, Default: s.name, Type: s.typ, Use: s.use, Active: true}
}

// canBecome says whether an account of kind a may be filed under kind b. What
// is on the balance sheet stays there, and costs stay costs.
func canBecome(a, b string) bool {
	same := func(set ...string) bool {
		var x, y bool
		for _, s := range set {
			x, y = x || s == a, y || s == b
		}
		return x && y
	}
	return a == b || same(AccCost, AccExpense, AccOtherExpense) || same(AccIncome, AccOtherIncome) ||
		same(AccAsset, AccFixed) || same(AccLiability, AccLoan)
}
