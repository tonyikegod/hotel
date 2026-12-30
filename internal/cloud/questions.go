package cloud

import (
	"fmt"
	"net/http"
)

// Common questions (T82): five on the "List your hotel" page,
// all 120 on /questions. Each answer says only what the system does today, so
// change it here when the system changes.

// Question is one question and its short answer. Top puts it on /for-hotels.
type Question struct {
	Q, A string
	Top  bool
}

// QuestionGroup is ten questions about one thing.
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
	if f := freeWords(b.FreeDays()); f != "" {
		if b.FoundingLeft > 0 {
			f += fmt.Sprintf(", for our first %d hotels: %s left", b.FoundingHotels, plural(b.FoundingLeft, "place"))
		}
		return f + ". " + priceAfter(b)
	}
	return priceAfter(b)
}

// priceAfter is priceWords without the free start.
func priceAfter(b BillingSettings) string {
	after := "It is "
	if b.FreeDays() > 0 {
		after = "After that it is "
	}
	switch {
	case b.PricePerRoomKobo <= 0 && b.MinimumKobo <= 0:
		return "There is no charge right now, and we will tell you the price before you pay anything."
	case b.PricePerRoomKobo <= 0:
		return after + Naira(b.MinimumKobo) + " a month."
	}
	after += Naira(b.PricePerRoomKobo) + " for each active room a month"
	if b.ExtraAfter > 0 {
		after += fmt.Sprintf(", %s for each one after the first %d", Naira(b.ExtraRoomKobo), b.ExtraAfter)
	}
	if b.MinimumKobo > 0 {
		after += ", and at least " + Naira(b.MinimumKobo) + " a month"
	}
	after += "."
	if b.YearMonths > 0 && b.YearMonths < 12 {
		after += fmt.Sprintf(" Pay for a whole year at once and %s free.", map[bool]string{true: "one month is", false: fmt.Sprintf("%d months are", 12-b.YearMonths)}[b.YearMonths == 11])
	}
	return after
}

// examplePrice is a month for a hotel with 20 rooms, or "" with no price set.
func examplePrice(b BillingSettings) string {
	if b.PricePerRoomKobo <= 0 {
		return ""
	}
	return Naira(billAmount(20, b))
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
	active := "A room that is switched on in your system on the day a bill is made. Rooms you have switched off are not counted."
	if b.CountHighest {
		active = "A room that is switched on in your system. A bill counts the most rooms you had switched on at the same time in the last month. Rooms that stayed switched off are not counted."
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
			{"Can I register from my phone?", "Yes. Open List your hotel and follow the sign-up steps in your phone's browser.", false},
			{"Can I list a hotel that is already here?", "If a directory entry is yours, use its claim option when available, or contact us to verify ownership.", false},
			{"Can I change my hotel's address?", "Yes. Use your owner settings to update the address and map location.", false},
			{"Do I get my own hotel web address?", "Yes. A registered hotel gets its own GHMS booking page.", false},
			{"Where can I learn the setup steps?", "Open the Help centre and choose Register your hotel or Set up rooms and payments.", false},
		}},
		{"price", "Price", []Question{
			{"How much does it cost?", priceWords(b), true},
			{"Do I need a card to start?", "No. You can set up your hotel without giving any payment details.", false},
			{"What is an active room?", active, false},
			{"How do I pay for the system?", "From your dashboard, by card, bank transfer or USSD through Paystack.", false},
			{"What if I pay late?", late, false},
			{"Where can I see the current subscription?", "Open your owner dashboard to see the subscription, any amount due and available payment options.", false},
			{"What if my hotel has only a few rooms?", "The pricing page shows the current per-room price and any minimum. Check it before choosing a plan.", false},
			{"Can I see my subscription bills?", "The owner dashboard shows your subscription and its bills.", false},
			{"Will guests pay my subscription fee?", "Guests pay for their stays; the hotel manages its own GHMS subscription.", false},
			{"Where do I find the latest price?", "Open List your hotel and read the Pricing section. It reflects the current platform settings.", false},
		}},
		{"bookings", "Bookings", []Question{
			{"How do guests book?", "They open your hotel's own page, pick their dates and a room, and book. Hotels that are ready also show in search on " + Brand() + ".", false},
			{"Can one room be sold twice?", "Not between your booking page and your front desk. The system checks the room again before it confirms a booking.", false},
			{"Can I stop online bookings for a while?", "Yes. Switch them off and on again whenever you like.", false},
			{"Can I change prices for weekends and holidays?", "Yes. Set weekend prices, and higher or lower prices for any dates, such as Christmas.", false},
			{"Does it work with Booking.com and Airbnb?", "You can link their calendars, room by room. Those sites update slowly, so a room can still sell twice. It is safer to keep some rooms on one site only.", false},
			{"Can I handle a walk-in guest?", "Yes. Staff can make a booking at the front desk and assign a room.", false},
			{"Can my desk book several rooms together?", "Yes. The staff app supports group bookings. Guests can also book 2 to 5 rooms for the same dates online, with one total, one code and one payment. Bank transfer is not offered for several rooms.", false},
			{"Can I block a room from sale?", "Yes. Staff can manage calendar blocks and room availability in the hotel system.", false},
			{"Can guests see room photos?", "Yes, when the hotel has uploaded photos for its rooms.", false},
			{"Can guests search for family stays?", "Yes. They can choose adults and children; a hotel room must have enough capacity for the party.", false},
		}},
		{"money", "Getting paid", []Question{
			{"How do guests pay?", "At the hotel, by transfer to your bank account, or online by card, transfer or USSD through Paystack. You set up the ones you want.", false},
			{"Does the money come to my hotel?", "Yes. Transfers go straight into your own account. Online payments are paid to your hotel's bank by Paystack once that is set up.", true},
			{"How do I know a transfer has come in?", "The guest can send you proof on WhatsApp. Check your bank, then tap Money received. The system never says a transfer arrived until you do.", false},
			{"Do guests get a receipt?", "Yes. Guests who pay online or by transfer get a link to a receipt they can download. Your front desk can print one too.", false},
			{"Who decides on cancellations and refunds?", "You do. You set the rule, and guests see it before they pay.", false},
			{"Can the desk record cash payments?", "Yes. Authorized staff can record cash and other supported payment methods on a guest's bill.", false},
			{"Can I charge restaurant orders to a room?", "Yes. Staff can charge eligible orders to a checked-in guest's bill.", false},
			{"What if a guest pays but has no confirmation?", "Use the payment status or contact the hotel with the payment reference. Do not pay again until the first payment is checked.", false},
			{"Can staff give discounts?", "Only if their permissions allow it. The hotel can require supervisor approval above a chosen amount.", false},
			{"Can I see what guests still owe?", "Yes. The desk and owner reports show outstanding balances.", false},
		}},
		{"offline", "No internet or no light", []Question{
			{"What happens when the internet goes down?", "With a computer at the hotel, your staff carry on as normal. Online booking pauses until the internet is back, so a room is never sold twice.", true},
			{"What happens when there is no light?", "The hotel's computer and Wi-Fi need power, from an inverter, a generator or a battery. If the computer goes off, saved work is kept.", false},
			{"Must I have a computer at the hotel?", "No. Without one, staff use any phone or computer, but they need internet to work.", false},
			{"What if the computer is stolen or spoils?", "Set up another one and bring your records back from the online copy. The old computer is locked out. You will create staff logins again.", false},
			{"Are my records backed up?", "Yes, every night. If you have a hotel computer, a copy of its records is also kept online.", false},
			{"Does the owner dashboard work offline?", "The remote dashboard needs internet. A paired hotel PC allows staff to continue supported local work.", false},
			{"Does online booking work during an outage?", "For a hotel using a local computer, online booking pauses until that computer reconnects.", false},
			{"What happens when internet returns?", "The hotel computer reconnects and sends changes to the online copy. Check the connection and sync status if there is a delay.", false},
			{"Can phones work on the hotel Wi-Fi?", "Yes, if the hotel PC and local Wi-Fi are running and the phones can reach the staff app.", false},
			{"Can two hotel computers run the same hotel?", "Only the currently paired computer is authorized to act as the hotel's edge server.", false},
		}},
		{"daily", "Daily work", []Question{
			{"What can my staff do with it?", "Check guests in and out, take payments, print bills, and follow cleaning, repairs, stock and parking.", false},
			{"Can staff use their phones?", "Yes. Cleaners, kitchen and front desk staff can all work from a phone.", false},
			{"Does it work for my bar and restaurant?", "Yes. Take orders, send them to the kitchen, and charge them to a guest's room. Stock goes down as you sell.", false},
			{"Can it print?", "Yes. It prints invoices on A4 paper, and bar receipts on small receipt printers.", false},
			{"Is it hard to learn?", "The first screen shows the everyday jobs as big buttons. A help guide is built in and opens without internet on the hotel's computer.", false},
			{"Can cleaners see their assigned rooms?", "Yes. Housekeeping staff can see their tasks and mark work as started or finished.", false},
			{"Can staff report a broken air conditioner?", "Yes. Use maintenance requests to record and follow repairs.", false},
			{"Can I track restaurant stock?", "Yes. Record stock movements and link stock items to menu sales.", false},
			{"Can cashiers close their shifts?", "Yes. Cashiers can record and close shifts; authorized staff can review the results.", false},
			{"Can I record hotel expenses?", "Yes. The hotel system includes expense recording and reports.", false},
		}},
		{"control", "Staying in control", []Question{
			{"Can I see my hotel when I am away?", "Yes. Your dashboard shows rooms, bookings and money from anywhere. You can also get Telegram alerts and a daily email.", true},
			{"Can I choose what each person sees?", "Yes. Every person has their own login, and you decide what they may see and do.", false},
			{"Can staff remove a bill without me knowing?", "Bill lines are never deleted. They are cancelled with a reason, and the activity log shows who did it and when.", false},
			{"Can I download my records?", "Yes. Download them as spreadsheets from your dashboard.", false},
			{"How do I get help?", "Send us a message from the Contact page and we will get back to you.", false},
			{"Can I see who changed a booking?", "Authorized staff can review the activity log for recorded changes.", false},
			{"Can I give staff different permissions?", "Yes. Choose roles and adjust permissions for authorized staff members.", false},
			{"Can I disable a former employee's account?", "Yes. An authorized administrator can disable staff access.", false},
			{"Can I receive a daily report by email?", "Yes, if the email service is configured and the owner enables daily reports.", false},
			{"Can I receive booking alerts on Telegram?", "Yes. Configure the owner's Telegram connection and choose the alerts you want.", false},
		}},
		{"discover", "Finding hotels", []Question{
			{"How do I find hotels near me?", "Open the home page and allow location when your browser asks: the hotels near you show by themselves. Or tap Near me later, or search for a town or area.", false},
			{"Can I search without sharing my location?", "Yes. Type a hotel name, city, area or state.", false},
			{"Can I search by my budget?", "Yes. The Find a hotel page offers a starting nightly price range for hotels with known prices.", false},
			{"Can I sort hotels by guest rating?", "Yes. The search filters include rating and a highest-rating sort for hotels with reviews.", false},
			{"Why does a hotel have no price?", "Directory-only properties may not have confirmed prices. Contact the hotel for current rates.", false},
			{"What is a directory listing?", "It is a hotel listed for discovery. It does not mean the property accepts reservations through GHMS.", false},
			{"What does verified hotel mean?", "It indicates a hotel has passed the platform's verification process; still check its current rooms and terms before booking.", false},
			{"Can I save hotels to compare later?", "Yes. Tap the heart on a hotel, then open Saved. The list stays on your device.", false},
			{"Can I get directions to a hotel?", "Yes. Use the directions or map link on its listing, where available.", false},
			{"Can I share a hotel with someone?", "Yes. Copy its page address or use the available sharing link.", false},
		}},
		{"guests", "Guest reservations and stays", []Question{
			{"Do I need an account to book a room?", "The guest booking form asks for your details; follow the instructions shown on the hotel's page.", false},
			{"How do I check room availability?", "Search with your dates, guests and number of rooms. Hotels that take bookings here say if they have a room free and the price of the whole stay. Or open a hotel's page and pick your dates.", false},
			{"What if my selected room is sold out?", "Choose another room or check the alternative dates shown, when available.", false},
			{"Can I pay when I arrive?", "Yes, when the hotel offers Pay at hotel. Check the payment choices before confirming.", false},
			{"Is my final booking price shown first?", "The booking form shows the room charge, applicable taxes and total, before you choose how to pay.", false},
			{"How do I know my booking is confirmed?", "Check the confirmation page or the hotel's message. A payment received message alone may not mean a booking is confirmed.", false},
			{"Can I ask to cancel a booking?", "Use the cancellation option on your booking link if available, or contact the hotel. Its cancellation policy applies.", false},
			{"Can I change my stay dates?", "Contact the hotel to request a change. It depends on availability, rates and the hotel's rules.", false},
			{"How do I leave a hotel review?", "Eligible guests may receive a review link after their stay. Use the link to submit genuine feedback.", false},
			{"What if I lose my booking reference?", "Contact the hotel using your booking details. Do not post private information in a public comment.", false},
		}},
		{"jobs", "Hotel jobs", []Question{
			{"Can a hotel post a job vacancy?", "Yes. A registered hotel can post vacancies from its owner dashboard.", false},
			{"Where do I look for hotel jobs?", "Open Jobs on GHMS and browse the vacancies listed there.", false},
			{"How do I apply for a hotel job?", "Open the vacancy and use its application form or listed contact option.", false},
			{"Do I upload a CV to apply?", "The GHMS application is a short form. Follow any further instructions from the hotel.", false},
			{"Who receives my job application?", "Your application is sent to the hotel you apply to.", false},
			{"Can I advertise that I want hotel work?", "Yes. Use the option to post the work you want, and verify your phone as instructed.", false},
			{"Can anyone see my full phone number?", "For a work-wanted post, the public sees limited information. Registered hotels can see your contact details.", false},
			{"Can I remove my work-wanted post?", "Yes. Use the removal option on the jobs page.", false},
			{"How long is a work-wanted post visible?", "The privacy policy says the post is deleted after 60 days, or when you remove it sooner.", false},
			{"Does GHMS guarantee I will get a job?", "No. Hotels make their own hiring decisions.", false},
		}},
		{"privacy", "Privacy and safety", []Question{
			{"Where is the full privacy policy?", "Open Privacy in the footer to read what information GHMS collects, uses and shares.", false},
			{"Where are the terms of use?", "Open Terms in the footer. Read them before using GHMS.", false},
			{"Does GHMS store my card number?", "The privacy policy says card details go to Paystack; GHMS receives the payment reference, amount and result.", false},
			{"Does GHMS keep my precise location?", "The location you share for nearby hotel search is used to find hotels and is not stored by GHMS, as explained in the privacy policy.", false},
			{"Who can open my booking receipt link?", "Anyone you share the private receipt link with can open it. Keep the link private.", false},
			{"Can I correct my personal information?", "Yes. Contact GHMS or the hotel that holds your booking information. See the privacy policy.", false},
			{"Can I ask for my data to be deleted?", "Yes. Make a request through Contact. Information that must be kept may not be deleted immediately.", false},
			{"Can I report wrong hotel information?", "Yes. Use the correction option on a directory listing or the Contact page.", false},
			{"Who can see my hotel's records?", "Access is limited by hotel and staff permissions. Keep each person's sign-in details private.", false},
			{"Can I change my advertising choices?", "If measurement and advert tools are enabled, use the consent controls explained on the privacy page.", false},
		}},
		{"setup", "Setup and support", []Question{
			{"How do I add a room type?", "Use the hotel setup screens. The Help centre's room and payment guide shows the steps.", false},
			{"Can I add hotel facilities and house rules?", "Yes. Manage property details and house rules using the owner dashboard.", false},
			{"Can I upload my own hotel photographs?", "Yes. Upload photographs you are authorized to use through your hotel settings.", false},
			{"Can I connect my hotel computer later?", "Yes. Use the supported pairing process in the owner dashboard and follow the hotel computer setup guide.", false},
			{"Can I use GHMS without a Windows PC?", "Yes. Cloud-only hotels use the online staff app. The local Windows PC is for the supported offline setup.", false},
			{"Can I run GHMS on a tablet?", "Yes. The browser-based staff and owner interfaces support phones, tablets and computers.", false},
			{"Where can I learn to use the front desk?", "Open the Help centre and select Run the front desk for the illustrated guide.", false},
			{"Can I manage room power from GHMS?", "Yes, with supported equipment and proper setup. Ask for help before changing electrical installations.", false},
			{"What if I cannot sign in?", "Use the available account recovery option, or contact support. Never send your password or PIN.", false},
			{"How do I report a technical problem?", "Use Contact and describe the page, time and problem. Do not include passwords, card numbers or guest private records.", false},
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
	d["Free"], d["Billing"], d["PriceWords"], d["PriceAfter"], d["Example"], d["Contact"] = freeWords(b.FreeDays()), b, priceWords(b), priceAfter(b), examplePrice(b), contactDetails()
	if r.URL.Path == "/questions" {
		d["Questions"] = groups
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
