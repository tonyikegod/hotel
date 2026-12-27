package cloud

// Real places on the "Popular destinations" tiles (T161). Every photo is one
// its photographer lets anyone use, businesses included, if they are named:
// the credits are on the terms page (#photos), linked from under the tiles.
// A picture shows a well-known place in the state and never a hotel. A state
// without one here keeps our own drawing (scenes in guide_home.go).
//
// To add a state: save a 520 x 591 images/land-<name>.webp of 60 KB or less
// and a line here. Take only photos marked public domain, CC BY or CC BY-SA.

type landmark struct {
	State, Name  string // where it is, and what the picture shows
	Pic          string // images/land-<Pic>.webp
	By           string // the photographer, as they ask to be named
	File         string // its page on Wikimedia Commons
	Licence, Ver string // "by" or "by-sa", and the version
}

func (l landmark) Source() string { return "https://commons.wikimedia.org/wiki/File:" + l.File }
func (l landmark) LicenceURL() string {
	return "https://creativecommons.org/licenses/" + l.Licence + "/" + l.Ver + "/"
}
func (l landmark) LicenceName() string {
	return map[string]string{"by": "CC BY ", "by-sa": "CC BY-SA "}[l.Licence] + l.Ver
}

var landmarks = []landmark{
	{"FCT", "Aso Rock, Abuja", "fct", "Mark Fischer", "Aso_Rock_as_seen_from_the_IBB_golf_course_in_Abuja,_Nigeria.jpg", "by-sa", "2.0"},
	{"Cross River", "Obudu mountains", "cross-river", "MediaMOF", "Mountains_view,_Obudu_Mountain_resort,_Cross_river_state.jpg", "by-sa", "4.0"},
	{"Delta", "River Niger Bridge, Asaba", "delta", "MediaMOF", "River_Niger_bridge._Asaba,_Delta_state.jpg", "by-sa", "4.0"},
	{"Enugu", "Ngwo hills, Enugu", "enugu", "Philip Emeka", "Enugu_ngwo_hill.jpg", "by-sa", "4.0"},
	{"Kano", "Kofar Nassarawa gate, Kano", "kano", "Suleiman Umar, Aminu Abdullahi and Abubakar Yusuf, www.kanostreetsonosm.org.ng", "Kofar_Nasarawa_-_Kano_City_Gate.jpg", "by-sa", "4.0"},
	{"Lagos", "Lekki-Ikoyi Link Bridge, Lagos", "lagos", "Olasunkanmiariyo", "Lekki_link_bridge.jpg", "by-sa", "4.0"},
	{"Niger", "Zuma Rock", "niger", "Jeff Attaway", "Zuma_Rock.jpg", "by", "2.0"},
	{"Ogun", "Olumo Rock, Abeokuta", "ogun", "Adedayo Adesilola", "Olumo_Rock,_Abeokuta.jpg", "by-sa", "4.0"},
	{"Oyo", "Cocoa House, Ibadan", "oyo", "Ayorinde Ogundele", "Cocoa_House.jpg", "by-sa", "4.0"},
	{"Rivers", "Port Harcourt Pleasure Park", "rivers", "Kensyoke", "PH_Pleasure_Park,_Rivers_State.jpg", "by-sa", "4.0"},
}

// landmarkOf is the state's well-known place, or nil.
func landmarkOf(state string) *landmark {
	for i := range landmarks {
		if landmarks[i].State == state {
			return &landmarks[i]
		}
	}
	return nil
}

// sceneAlt says what the picture is, for people who can't see it. A drawing
// shows no real place, so it says nothing.
func sceneAlt(state string) string {
	if l := landmarkOf(state); l != nil {
		return l.Name
	}
	return ""
}
