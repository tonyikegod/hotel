package cloud

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"regexp"
	"strings"
)

// The help centre (T158): short guides at /help for guests, hotels and people
// looking for hotel work, each step with a picture of the real screen. The
// words say only what the site does today: change them here when it changes,
// and take the pictures again with tools/uicheck/handbook.py.

// HelpStep is one thing to do. Words between ** are what to tap or type.
type HelpStep struct {
	Title, Text string
	Shot, Alt   string // a picture in platform_web/help, and what it shows
	Tip         string
}

// HelpGuide is one handbook.
type HelpGuide struct {
	Slug, Name, Short string
	For               string // whose guide it is
	Foot              string // a shorter name for the foot of every page, if it needs one
	Need              []string
	Steps             []HelpStep
	Do, DoURL         string // the button that starts the job
	Ask               []Question
}

func (g HelpGuide) URL() string { return "/help/" + g.Slug }

// helpFor are the three groups on the help page, in order.
var helpFor = [][2]string{{"guests", "For guests"}, {"hotels", "For hotels"}, {"work", "For people looking for work"}}

func helpGuides(b BillingSettings) []HelpGuide {
	free := freeWords(b.FreeDays())
	if free != "" {
		free += ", and you don't need a card to start."
	} else {
		free = "You don't need a card to start."
	}
	listed := "Search for it first. If it is there, open it to see what you can do."
	if claimsOn() {
		listed = "Open its page and tap **Claim this hotel**. Once we have checked that it is yours, you can add your rooms and prices."
	}
	return []HelpGuide{
		{Slug: "book", Name: "Find and book a hotel", Short: "Search by town or by what is near you, then book or call the hotel.", For: "guests",
			Need: []string{"A phone or computer with internet", "Your name and phone number"}, Do: "Find a hotel", DoURL: "/find",
			Steps: []HelpStep{
				{"Search for a town or a hotel", "Type a hotel, town or area. Enter your dates, adults and children, then tap **Search**. For nearby hotels, tap the **pin** and allow location access.", "book-search", "The home page with the search box ringed", ""},
				{"Choose a hotel", "Use **Filters** to choose a nightly budget or guest rating. Prices here are starting rates. Tap **Check availability** to see which rooms fit your group and the total for your dates. Tap the heart to save a hotel.", "book-list", "Search results with the Check availability button ringed", ""},
				{"Pick your dates and a room", "Choose when you arrive and leave, then tap **Check availability**. The price for your whole stay shows under each room. Tap **Book this room**.", "book-room", "A room with its price and the Book this room button ringed", ""},
				{"Give your name and phone", "Check your dates, guest count, taxes, total and cancellation terms. Enter your name and phone. Choose an offered payment method. If a payment is still being checked, keep its reference and contact the hotel before paying again.", "book-form", "The booking form with the Confirm booking button ringed", "Paying by transfer? If your bank shows a different account name from the one on the page, stop and call the hotel."},
				{"Keep your booking code", "Take a screenshot of this page. Show the code at reception, with your ID.", "book-done", "A confirmed booking with its code and QR picture", ""},
				{"Can't book online? Call", "A hotel marked **Call to book** or **No online booking yet** can't be booked on " + Brand() + ". Where we have a checked number, tap **Call** to ask for the price and a room.", "book-call", "A directory hotel's page with the Call button ringed", ""},
			},
			Ask: []Question{
				{Q: "How do I change or cancel?", A: "Call the hotel. Its number is on your booking page. If you were sent a receipt link, you can also ask to cancel from there."},
				{Q: "Why don't I see hotels near me?", A: "Your phone may be blocking your location, or we may not yet have a checked map position for hotels close to you. Search for your town instead."},
				{Q: "A hotel's details are wrong. What can I do?", A: "Open the hotel's page and tap **Something wrong here?** A person checks every report."},
			}},
		{Slug: "register", Name: "Register your hotel", Short: "Get your own booking page in a few minutes, from your phone.", For: "hotels",
			Need: []string{"A Nigerian mobile number that is with you", "Your hotel's address", "One or two photos of the hotel"}, Do: "Register your hotel", DoURL: "/signup",
			Steps: []HelpStep{
				{"Confirm your phone", "Open **List your hotel** and tap the button to start. Type your mobile number, and your email if the page asks for it. Tick the box and tap **Send code**.", "reg-phone", "The first sign-up step with the Send code button ringed", "Guests will see this phone number on your hotel page."},
				{"Type the code", "You get six numbers. They work for 10 minutes. If nothing comes, wait a minute and tap the button to send it again.", "reg-code", "The code step with the Verify button ringed", ""},
				{"Name your hotel", "We make a web address from the name. Pick a shorter one if you like. This is the address you give to guests.", "reg-name", "The hotel name step with the new web address ringed", ""},
				{"Make your account, then choose how to run it", "Give the owner's name and a password of at least 10 characters. Then choose a plan. **Cloud only** works on any phone or laptop and needs internet. **Offline + online** also needs a Windows computer at the hotel, and the front desk goes on working when the internet is down.", "reg-plan", "The two plans, Offline + online and Cloud only", "Not sure? Start with Cloud only. You can change it later."},
				{"Put your hotel on the map", "Type your address. Then, if you are at the hotel, stand near the entrance and tap **Use my current location**. If you are somewhere else, move the pin to your gate by hand.", "reg-pin", "The map step with Use my current location ringed", "Guests get directions to this pin, so a wrong one sends them to the wrong place."},
				{"Add photos", "Start with the front of the building. The first photo becomes your cover. You can skip this and add photos later.", "reg-photo", "Two hotel photos added, with the Next button ringed", ""},
				{"Check everything and create it", "Nothing is public until you tap **Create hotel**. Use **Back** to change anything.", "reg-review", "The last check with the Create hotel button ringed", ""},
				{"Your hotel is registered", "To show in search, your hotel still needs a room with a price, and a photo. The next guide shows you how.", "reg-done", "The page that says the hotel is registered, with the dashboard button ringed", "If you chose Offline + online, this page also shows a code for the hotel's computer. It works for 24 hours. Contact us if you want help with it."},
			},
			Ask: []Question{
				{Q: "What does it cost?", A: free + " See the prices under List your hotel."},
				{Q: "My hotel is already listed. What do I do?", A: listed},
				{Q: "I forgot my password", A: "On the owner login page, tap **Reset password**. We send a code to your phone or email."},
			}},
		{Slug: "set-up", Name: "Set up rooms and payments", Short: "What to do after you register, so guests can find you and book.", For: "hotels",
			Need: []string{"Your room types, room numbers and prices", "Photos of your rooms", "The hotel's bank account number, to take transfers"}, Do: "Open the owner dashboard", DoURL: "/owner/",
			Steps: []HelpStep{
				{"Sign in to your staff app", "At the bottom of your hotel's page, tap **Hotel staff and owner login**, then **Staff login**. The username is **admin**, with the password you chose when you registered.", "set-login", "The staff login with the Log in button ringed", "With a hotel computer, staff sign in on the hotel's own Wi-Fi, with the login made on that computer."},
				{"Add your room types and prices", "Open **More**, then **Setup**. The first page is **Room types**. Add one for each kind of room, such as Standard, with its price for a night. Keep **Sell online** ticked and tap **Save**.", "set-type", "The room type form with the rate per night ringed", ""},
				{"Add each room", "Choose **Rooms** at the top of Setup. If there are rooms already, tap **Add a room**. Type a room number, choose its type and tap **Save**. Do this for every room you sell.", "set-room", "The Add room form with the Save button ringed", ""},
				{"Give each worker a login", "Choose **Staff** at the top of Setup and tap **Add a person**. Type a username, a name and a password, and choose the person's role. The role decides what they can see and do.", "set-staff", "The Add staff form with the role ringed", "Don't share one login. The activity log can only show who did what if each person has their own."},
				{"Add photos of your rooms", "Now open the **owner dashboard** and sign in with your phone or email. Open **More**, then **Booking page**. Add photos under each room type. Large photos are made smaller for you.", "set-photos", "The room photos part of the Booking page screen", ""},
				{"Take bank transfers", "Open **Payments**, then **Add your bank account**. Fill in the bank, the account number and the name as the bank shows it, then confirm with your dashboard password. Guests pay straight into this account.", "set-bank", "The bank account form on the Payments screen", "Always check your bank before you tap Money received. A picture of a transfer is not proof."},
				{"Check that guests can find you", "Open **More**, then **Listing and reviews**. When it says **Listed in the directory · Yes**, you are in search. If it says No, it tells you what is missing. Then make a test booking on your own page.", "set-listing", "The Listing screen with Listed in the directory, Yes, ringed", ""},
			},
			Ask: []Question{
				{Q: "Can guests pay by card?", A: "Yes, through Paystack, once it is set up for your hotel. Contact us and we will help you."},
				{Q: "Can I charge more at weekends or Christmas?", A: "Yes. Set a Friday and Saturday price on the room type. For other dates, use Setup, then Seasons & taxes."},
				{Q: "Can I stop online booking for a while?", A: "Yes. In the owner dashboard, open Settings and switch online booking off. Switch it on again when you are ready."},
			}},
		{Slug: "hotel-computer", Name: "Set up your hotel computer", Short: "One file and one code, so the front desk works without internet.", For: "hotels", Foot: "Hotel computer",
			Need: []string{"A Windows 10 or 11 computer (64-bit) that stays on at the hotel", "An administrator's sign-in on that computer", "Internet while you set it up", "Your owner dashboard login"}, Do: "Open the owner dashboard", DoURL: "/owner/",
			Steps: []HelpStep{
				{"Download the setup file", "On the hotel's computer, sign in to your **owner dashboard** and open **Settings**, then **Set up the hotel computer**. Tap **Download for Windows**. If the internet cuts, the download goes on where it stopped.", "pc-get", "The settings page with Download for Windows ringed", "Only take this file from your dashboard on " + Brand() + ". Don't open one that someone sends you."},
				{"Get your connection code", "On the same page, tap **Get a connection code**. It joins this computer to your hotel. It works once, for 24 hours. You can always get another.", "pc-code", "The settings page with a connection code ringed", ""},
				{"Open the file", "Double-click **GHMS-Setup.exe** and say yes when Windows asks. If Windows says it protected your PC, tap **More info**, look that the name is GHMS-Setup.exe, then **Run anyway**. Tap **Next**. Setup looks over the computer, and says what to do if something is wrong. Tap **Next** again.", "pc-open", "The first window of the setup with Next ringed", "Replacing a computer that broke? Tick that on the page for the code, and your records come back from " + Brand() + "."},
				{"Type the code and choose a password", "Type the code, then a password for the first staff login, twice. Tap **Install**. If something is wrong, setup says what it is and you can try again. Then wait a minute or two.", "pc-type", "The setup page for the code and password, with the code ringed", "Write the password down and keep it safe. We can't see it."},
				{"Open the staff app", "Your hotel's name is now on the desktop: double-click it to open the system. The last page shows a code for staff phones on the hotel's Wi-Fi. Sign in as **admin** with your new password. Then add your rooms under **Setup**: they show on your booking page by themselves.", "pc-ready", "The last page of the setup with the code for staff phones ringed", "Leave this computer on. Guests can book online only while it is awake and has internet."},
			},
			Ask: []Question{
				{Q: "The file isn't there to download.", A: "Then it isn't ready yet. Contact us and we will help you."},
				{Q: "Staff phones can't open the address.", A: "They must be on the same Wi-Fi as the computer. If Windows treats that Wi-Fi as a public one, open the setup file again and tick that it is the hotel's own."},
				{Q: "Do I lose anything when I open a newer setup file?", A: "No. It makes a copy of your records first, and puts the old version back if the new one doesn't start."},
				{Q: "I replaced a computer. Where are the staff logins?", A: "Rooms, bookings, bills and stock come back. Logins don't, because passwords never leave the hotel. Sign in as **admin** and add each person again under **Setup**, then **Staff**."},
				{Q: "How do I remove it?", A: "In Windows, open Settings, then Apps. Your hotel's records stay on the computer unless you tick the box to delete them."},
			}},
		{Slug: "front-desk", Name: "Run the front desk", Short: "Book a walk-in guest, check in, take payment and check out.", For: "hotels",
			Need: []string{"Your own staff login", "A phone, tablet or computer"}, Do: "List your hotel", DoURL: "/for-hotels",
			Steps: []HelpStep{
				{"Start on your first screen", "It shows who arrives, who leaves and which rooms are ready. The big buttons are the jobs you do most.", "desk-home", "The front desk screen with today's numbers and quick buttons", ""},
				{"Book a walk-in guest", "Tap **New walk-in**. Choose the dates and a free room, then type the guest's name and phone. Save once. If the network is slow, look in **Bookings** before you try again.", "desk-new", "The New booking screen with dates and free rooms", ""},
				{"Check a guest in", "Tap **Check in** beside the guest. Look at their ID and confirm the dates and the room first.", "desk-in", "Today's guests with a Check in button ringed", "A booking code alone doesn't prove that a guest has paid."},
				{"Take a payment", "Open **Take payment** to see who still owes. Tap **Take payment** beside the guest.", "desk-pay", "Guests who still owe, with a Take payment button ringed", ""},
				{"Say how they paid", "Check the amount, choose cash, POS, transfer or other, and tap the button to take it. For a transfer, check the bank first. You can print a receipt.", "desk-take", "The payment form with the button that takes the money ringed", ""},
				{"Check the guest out", "Open the guest's bill. Make sure room charges and food are on it and that nothing is owed. Then tap **Check out**. The room goes to housekeeping.", "desk-out", "A guest's bill with the Check out button ringed", ""},
			},
			Ask: []Question{
				{Q: "I made a mistake on a bill", A: "Cancel the line and give a reason. Lines are never deleted, so the owner can always see what happened."},
				{Q: "The internet is down. What do I do?", A: "With a hotel computer, carry on as normal on the hotel's Wi-Fi. Without one, wait until the internet is back."},
				{Q: "Where is the full staff handbook?", A: "In the staff app, open **More**, then **Help for this screen**. It also covers cleaning, the kitchen, stock and closing the day."},
			}},
		{Slug: "hire", Name: "Post a hotel job", Short: "Advertise for staff free, see who applied, and call people looking for work.", For: "hotels",
			Need: []string{"A hotel registered on " + Brand(), "The owner's login"}, Do: "Open the owner dashboard", DoURL: "/owner/",
			Steps: []HelpStep{
				{"Open Jobs", "Sign in to the **owner dashboard**. Tap **More**, then **Jobs**.", "hire-menu", "The owner dashboard menu with Jobs ringed", ""},
				{"Tap Post a job", "It is free, and you can have several jobs open.", "hire-start", "The Jobs screen with the Post a job button ringed", ""},
				{"Say what the job is", "Give it a clear title, such as Receptionist. Choose the kind of work, full-time or part-time, and the town.", "hire-form", "The job form filled in for a receptionist", ""},
				{"Add the pay and details, then post it", fmt.Sprintf("Say what the work is, the hours and when it starts. Jobs that show the pay are easier to decide on. Choose the last day it shows, up to %d days away, and tap **Post the job**.", jobDaysMax), "hire-send", "The end of the job form with the Post the job button ringed", "Never ask anyone for money to apply, interview or start."},
				{"See who applied", "Tap **Applications**. Call or WhatsApp the people you want to meet.", "hire-apps", "An application with the Call button ringed", "Applications are deleted after six months."},
				{"Look for staff yourself", "Tap **Find staff** to see people who want hotel work. Choose a state and a kind of work, and call them.", "hire-people", "The Find staff screen with a person and the Call button ringed", "These people agreed that hotels may call them about work. Don't share their numbers."},
				{"Close the job when you have someone", "Under **Your jobs**, tap **Close**. The job leaves the site at once, so people stop calling.", "hire-live", "An open job with its applications and the Close button", ""},
			},
			Ask: []Question{
				{Q: "Where does my job show?", A: "On " + Brand() + "/jobs, with your hotel's name. Search engines such as Google can show it too, but they decide when."},
				{Q: "My hotel isn't registered. Can I post?", A: "Register it first. Jobs come only from hotels that have an account here."},
				{Q: "How long does a job stay up?", A: fmt.Sprintf("Until the last day you choose. That is %d days away unless you change it.", jobDaysDefault)},
			}},
		{Slug: "work", Name: "Find hotel work", Short: "Apply for jobs at hotels, or post the work you want so hotels call you.", For: "work",
			Need: []string{"A Nigerian mobile number", "No CV needed"}, Do: "See hotel jobs", DoURL: "/jobs",
			Steps: []HelpStep{
				{"Search for a job", "Open **Jobs**. Choose the kind of work and your state, then tap **Find jobs**.", "job-find", "The jobs page with the Find jobs button ringed", ""},
				{"Open a job you like", "Look at the pay, the place and the last day. Tap **Apply**, or call the hotel if it shows a number.", "job-list", "A job in the list with the Apply button ringed", ""},
				{"Send your application", "Type your name, your phone number and a few words about your experience. Check the number twice: the hotel calls it.", "job-apply", "The application form with the Send my application button ringed", ""},
				{"Wait for the call", "The hotel can now see your name and number. Keep your phone on, and apply for other jobs too.", "job-sent", "The page that says the application was sent", ""},
				{"Post the work you want", "Hotels also look for people. Open **Post the work you want**, say what you do and where, and tap **Text me a code**.", "job-post", "The form to post the work you want with the Text me a code button ringed", "Only hotels registered here see your number. Everyone else sees your first name, the work and your town."},
				{"Type the code to finish", fmt.Sprintf("Type the six numbers we text you and tap **Post it**. Your post shows for %d days. Post again to keep it up.", seekerDays), "job-code", "The code page with the Post it button ringed", ""},
			},
			Ask: []Question{
				{Q: "Must I pay to get a job?", A: "No. Never pay for an interview, a form, a uniform or a job. If a hotel asks you for money, tell us from the Contact page."},
				{Q: "I found work. How do I take my post down?", A: "On the Jobs pages, open **Remove your post**, type your number and enter the code we text you. Your post and number are deleted."},
				{Q: "Is it free?", A: "Yes. Looking for jobs, applying and posting the work you want are all free."},
			}},
	}
}

var bold = regexp.MustCompile(`\*\*([^*]+)\*\*`)

// rich shows words between ** in bold. Everything else is shown as typed.
func rich(s string) template.HTML {
	return template.HTML(bold.ReplaceAllString(template.HTMLEscapeString(s), "<b>$1</b>"))
}

// shotSize is a picture's width and height, read from its first bytes, so the
// page keeps its place while pictures load. Ours are plain (VP8) WebP files.
func shotSize(name string) [2]int {
	b, err := platform.ReadFile("platform_web/help/" + name + ".webp")
	if err != nil || len(b) < 30 || string(b[12:16]) != "VP8 " {
		return [2]int{}
	}
	return [2]int{int(b[26]) | int(b[27]&0x3f)<<8, int(b[28]) | int(b[29]&0x3f)<<8}
}

func (s *Server) helpPage(w http.ResponseWriter, r *http.Request) {
	b, err := s.control.BillingSettings(r.Context())
	if err != nil {
		s.writeErr(w, err)
		return
	}
	d := map[string]any{"Tile": platformPolicy(w), "Path": r.URL.Path, "Canonical": s.cfg.PublicURL + r.URL.Path, "Groups": helpFor, "Contact": contactDetails()}
	guides, slug := helpGuides(b), r.PathValue("guide")
	d["Guides"] = guides
	crumbs := []crumb{{"Home", "/"}, {"Help", "/help"}}
	d["Title"], d["Desc"] = "Help and how-to guides", "Step-by-step guides with pictures: book a hotel, register your hotel, take payments, post a hotel job and find hotel work."
	name := "Help"
	if slug != "" {
		var g *HelpGuide
		for i := range guides {
			if guides[i].Slug == slug {
				g = &guides[i]
			}
		}
		if g == nil {
			http.NotFound(w, r)
			return
		}
		d["G"], d["Title"], d["Desc"] = g, g.Name, g.Short+" A step-by-step guide with pictures."
		crumbs, name = append(crumbs, crumb{g.Name, g.URL()}), "Help: "+g.Name
	}
	d["Schema"] = graph(s.trail(crumbs...))
	s.dress(w, r, d)
	s.visited(r, name)
	var page bytes.Buffer
	if err := platformPages.ExecuteTemplate(&page, "help.html", d); err != nil {
		s.writeErr(w, err)
		return
	}
	sendPage(w, r, page.Bytes())
}

// helpPaths are the help pages, for the site map.
func helpPaths() []string {
	out := []string{"/help"}
	for _, g := range helpGuides(BillingSettings{}) {
		out = append(out, g.URL())
	}
	return out
}

// helpLinks are the guides for the foot of every page.
func helpLinks() [][2]string {
	var out [][2]string
	for _, g := range helpGuides(BillingSettings{}) {
		name := g.Name
		if g.Foot != "" {
			name = g.Foot
		}
		out = append(out, [2]string{g.URL(), strings.TrimSpace(name)})
	}
	return out
}
