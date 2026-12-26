package cloud

import (
	"fmt"
	"net/http"
)

// The questions hotel owners ask (T82): five on the "List your hotel" page,
// all 35 on /questions. Each answer says only what the system does today, so
// change it here when the system changes.

// Question is one question and its short answer. Top puts it on /for-hotels.
type Question struct {
	Q, A string
	Top  bool
}

// QuestionGroup is five questions about one thing.
type QuestionGroup struct {
	ID, Name string
	List     []Question
}

// freeWords is the free start as people say it: "Your first year is free".
func freeWords(days int) string {
	switch {
	case days <= 0:
		return ""
	case days == 365:
		return "Your first year is free"
	case days == 1:
		return "Your first day is free"
	}
	return fmt.Sprintf("Your first %d days are free", days)
}

// priceWords is what we charge, in one honest sentence. With no price set
// nobody is charged, and the page must not call that "₦0 per room".
func priceWords(b BillingSettings) string {
	if f := freeWords(b.TrialDays); f != "" {
		return f + ". " + priceAfter(b)
	}
	return priceAfter(b)
}

// priceAfter is priceWords without the free start.
func priceAfter(b BillingSettings) string {
	after := "It is "
	if b.TrialDays > 0 {
		after = "After that it is "
	}
	switch {
	case b.PricePerRoomKobo <= 0 && b.MinimumKobo <= 0:
		return "There is no charge right now, and we will tell you the price before you pay anything."
	case b.PricePerRoomKobo <= 0:
		return after + Naira(b.MinimumKobo) + " a month."
	}
	after += Naira(b.PricePerRoomKobo) + " for each active room a month"
	if b.MinimumKobo > 0 {
		after += ", and at least " + Naira(b.MinimumKobo) + " a month"
	}
	return after + "."
}

// examplePrice is a month for a hotel with 20 rooms, or "" with no price set.
func examplePrice(b BillingSettings) string {
	if b.PricePerRoomKobo <= 0 {
		return ""
	}
	return Naira(max(20*b.PricePerRoomKobo, b.MinimumKobo))
}

func questions(b BillingSettings, c signupChecks) []QuestionGroup {
	// What a new hotel confirms is the platform's choice (T116), so the
	// answers follow it (T151).
	confirm, email := "Confirm your phone with a code", "No. Your Nigerian mobile number is enough to register and sign in."
	if c.Email {
		confirm, email = "Confirm your email with a code", "Yes, for now. We send your code there. You sign in with it, and also give us your Nigerian mobile number."
		if c.SMS {
			confirm, email = "Confirm your phone and email with a code", "Yes. We send a code to your phone and one to your email. You can sign in with either."
		}
	}
	late := "We remind you first. "
	if b.GraceDays > 0 {
		late += fmt.Sprintf("If it is still unpaid %d days after it was due, online", b.GraceDays)
	} else {
		late += "If it stays unpaid, online"
	}
	late += " booking, guest messages and your dashboard pause until you pay. The front desk keeps working and nothing is deleted."
	return []QuestionGroup{
		{"start", "Getting started", []Question{
			{"How do I list my hotel?", confirm + ", pin your hotel on the map, then add your rooms, prices and a photo.", false},
			{"Do I need an email address?", email, false},
			{"What do I need to begin?", "A phone or computer with internet. To keep working when the internet is down, you also need a Windows computer at the hotel.", true},
			{"Is it right for a small guest house?", "Yes. Use only what you need. The bar, kitchen, stock and room power parts can wait, or stay unused.", false},
			{"Can I look at it first?", "Yes. The demo page shows real screens with sample data, and you can ask us to call you and show you round.", false},
		}},
		{"price", "Price", []Question{
			{"How much does it cost?", priceWords(b), true},
			{"Do I need a card to start?", "No. You can set up your hotel without giving any payment details.", false},
			{"What is an active room?", "A room that is switched on in your system on the day a bill is made. Rooms you have switched off are not counted.", false},
			{"How do I pay for the system?", "From your dashboard, by card, bank transfer or USSD through Paystack.", false},
			{"What if I pay late?", late, false},
		}},
		{"bookings", "Bookings", []Question{
			{"How do guests book?", "They open your hotel's own page, pick their dates and a room, and book. Hotels that are ready also show in search on " + Brand() + ".", false},
			{"Can one room be sold twice?", "Not between your booking page and your front desk. The system checks the room again before it confirms a booking.", false},
			{"Can I stop online bookings for a while?", "Yes. Switch them off and on again whenever you like.", false},
			{"Can I change prices for weekends and holidays?", "Yes. Set weekend prices, and higher or lower prices for any dates, such as Christmas.", false},
			{"Does it work with Booking.com and Airbnb?", "You can link their calendars, room by room. Those sites update slowly, so a room can still sell twice. It is safer to keep some rooms on one site only.", false},
		}},
		{"money", "Getting paid", []Question{
			{"How do guests pay?", "At the hotel, by transfer to your bank account, or online by card, transfer or USSD through Paystack. You set up the ones you want.", false},
			{"Does the money come to my hotel?", "Yes. Transfers go straight into your own account. Online payments are paid to your hotel's bank by Paystack once that is set up.", true},
			{"How do I know a transfer has come in?", "The guest can send you proof on WhatsApp. Check your bank, then tap Money received. The system never says a transfer arrived until you do.", false},
			{"Do guests get a receipt?", "Yes. Guests who pay online or by transfer get a link to a receipt they can download. Your front desk can print one too.", false},
			{"Who decides on cancellations and refunds?", "You do. You set the rule, and guests see it before they pay.", false},
		}},
		{"offline", "No internet or no light", []Question{
			{"What happens when the internet goes down?", "With a computer at the hotel, your staff carry on as normal. Online booking pauses until the internet is back, so a room is never sold twice.", true},
			{"What happens when there is no light?", "The hotel's computer and Wi-Fi need power, from an inverter, a generator or a battery. If the computer goes off, saved work is kept.", false},
			{"Must I have a computer at the hotel?", "No. Without one, staff use any phone or computer, but they need internet to work.", false},
			{"What if the computer is stolen or spoils?", "Set up another one and bring your records back from the online copy. The old computer is locked out. You will create staff logins again.", false},
			{"Are my records backed up?", "Yes, every night. If you have a hotel computer, a copy of its records is also kept online.", false},
		}},
		{"daily", "Daily work", []Question{
			{"What can my staff do with it?", "Check guests in and out, take payments, print bills, and follow cleaning, repairs, stock and parking.", false},
			{"Can staff use their phones?", "Yes. Cleaners, kitchen and front desk staff can all work from a phone.", false},
			{"Does it work for my bar and restaurant?", "Yes. Take orders, send them to the kitchen, and charge them to a guest's room. Stock goes down as you sell.", false},
			{"Can it print?", "Yes. It prints invoices on A4 paper, and bar receipts on small receipt printers.", false},
			{"Is it hard to learn?", "The first screen shows the everyday jobs as big buttons. A help guide is built in and opens without internet on the hotel's computer.", false},
		}},
		{"control", "Staying in control", []Question{
			{"Can I see my hotel when I am away?", "Yes. Your dashboard shows rooms, bookings and money from anywhere. You can also get Telegram alerts and a daily email.", true},
			{"Can I choose what each person sees?", "Yes. Every person has their own login, and you decide what they may see and do.", false},
			{"Can staff remove a bill without me knowing?", "Bill lines are never deleted. They are cancelled with a reason, and the activity log shows who did it and when.", false},
			{"Can I download my records?", "Yes. Download them as spreadsheets from your dashboard.", false},
			{"How do I get help?", "Send us a message from the Contact page and we will get back to you.", false},
		}},
	}
}

// addQuestions gives a page the price in words and its questions.
func (s *Server) addQuestions(r *http.Request, d map[string]any) error {
	b, err := s.control.BillingSettings(r.Context())
	if err != nil {
		return err
	}
	groups := questions(b, s.signupChecks(r.Context()))
	d["Free"], d["Billing"], d["PriceWords"], d["PriceAfter"], d["Example"], d["Contact"] = freeWords(b.TrialDays), b, priceWords(b), priceAfter(b), examplePrice(b), contactDetails()
	if r.URL.Path == "/questions" {
		d["Questions"] = groups
		return nil
	}
	n, top := 0, []Question{}
	for _, g := range groups {
		for _, q := range g.List {
			if n++; q.Top {
				top = append(top, q)
			}
		}
	}
	d["Top"], d["QuestionCount"] = top, n
	return nil
}
