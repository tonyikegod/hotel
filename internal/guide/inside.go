package guide

import (
	"maps"
	"strings"
)

// Names people search by that no hotel writes as its town (T243): local
// government areas, and a few airports and motor parks. Each is in the state,
// and where one town plainly is its seat, in the town given. The page says
// what was done with the name; it never calls a hotel "in" the area itself,
// because we don't have the areas' borders.
//
// Left out on purpose: areas called like a town or a part of one ("Nsukka",
// "Ikeja", "Ibadan North"), which search reads already, and names found in two
// states ("Surulere", "Obi", "Bassa", "Nasarawa", "Irepodun").

// LocalGovernment is what most of them are.
const LocalGovernment = "local government area"

// Inside is such a name with what it is.
type Inside struct{ Name, What, State, Town string }

var insides = func() map[string]Inside {
	m := map[string]Inside{}
	for _, l := range strings.Split(strings.TrimSpace(`
Lagos: Alimosho, Eti-Osa, Ibeju-Lekki=Lekki, Kosofe, Amuwo-Odofin=Festac, Oshodi-Isolo=Oshodi, Ifako-Ijaiye, Ajeromi-Ifelodun, Lagos Mainland, Shomolu, Somolu
Ogun: Ado-Odo/Ota=Ota, Obafemi-Owode, Ewekoro, Ijebu North East, Remo North, Yewa South=Ilaro
Oyo: Akinyele=Ibadan, Oluyole=Ibadan, Ona-Ara=Ibadan, Lagelu=Ibadan, Ido=Ibadan, Atiba=Oyo, Itesiwaju, Kajola
Osun: Olorunda=Osogbo, Atakunmosa West, Ede North=Ede
Ondo: Ose, Ile-Oluji/Okeigbo
Edo: Oredo=Benin City, Egor=Benin City, Ikpoba-Okha=Benin City, Ovia North East, Etsako West=Auchi, Esan West=Ekpoma
Delta: Oshimili South=Asaba, Oshimili North, Uvwie=Effurun, Ughelli North=Ughelli, Ika South=Agbor, Ethiope East=Abraka, Aniocha North
Rivers: Obio-Akpor=Port Harcourt, Obio/Akpor=Port Harcourt, Ikwerre, Ogba/Egbema/Ndoni=Omoku
Bayelsa: Kolokuma/Opokuma, Southern Ijaw
Akwa Ibom: Nsit Ubium, Ibesikpo Asutan, Esit Eket
Cross River: Calabar Municipal=Calabar, Odukpani
Abia: Osisioma Ngwa=Aba, Obingwa, Ukwa West
Imo: Owerri Municipal=Owerri, Mbaitoli, Ideato North
Anambra: Idemili North, Idemili South, Anaocha, Nnewi North=Nnewi, Ogbaru
Enugu: Igbo-Eze North, Udi, Nkanu West
Ebonyi: Ohaukwu, Ikwo, Afikpo North=Afikpo
Kwara: Ilorin West=Ilorin, Ilorin East=Ilorin, Ilorin South=Ilorin, Ifelodun Kwara
Niger: Chanchaga=Minna, Bosso=Minna
Plateau: Jos North=Jos, Jos South, Mangu
Kaduna: Chikun=Kaduna, Igabi=Kaduna, Sabon Gari Zaria=Zaria, Kaduna North=Kaduna, Kaduna South=Kaduna
Kano: Kano Municipal=Kano, Tarauni=Kano, Fagge=Kano, Gwale=Kano, Ungogo, Kumbotso
Borno: Jere=Maiduguri
Adamawa: Yola North=Yola, Yola South=Yola
Taraba: Ardo Kola
Sokoto: Wamako, Sokoto North=Sokoto, Sokoto South=Sokoto
FCT: Abuja Municipal, AMAC
airport/Lagos: Murtala Muhammed Airport=Ikeja, Murtala Mohammed Airport=Ikeja
airport/FCT: Nnamdi Azikiwe Airport
airport/Enugu: Akanu Ibiam Airport=Enugu
airport/Imo: Sam Mbakwe Airport=Owerri
airport/Kano: Aminu Kano Airport=Kano
airport/Cross River: Margaret Ekpo Airport=Calabar
airport/Akwa Ibom: Victor Attah Airport=Uyo
airport/Plateau: Yakubu Gowon Airport=Jos
park/Lagos: Jibowu=Yaba`), "\n") {
		where, names, _ := strings.Cut(l, ": ")
		what := LocalGovernment
		if kind, state, ok := strings.Cut(where, "/"); ok {
			what, where = kind, state
		}
		for _, x := range strings.Split(names, ", ") {
			name, town, _ := strings.Cut(x, "=")
			m[strings.Join(plain(name), " ")] = Inside{name, what, where, town}
		}
	}
	// "International" is usually left out, and as often said.
	for k, x := range maps.Clone(m) {
		if x.What == "airport" {
			m[strings.Replace(k, " airport", " international airport", 1)] = x
		}
	}
	return m
}()

// takeInside puts the town or state in place of such a name. A hotel of that
// name, and a real town, come first.
func (f *finder) takeInside(p *Plan, w []string) []string {
	for n := min(5, len(w)); n > 0; n-- {
		for i := 0; i+n <= len(w); i++ {
			k := strings.Join(w[i:i+n], " ")
			x, ok := insides[k]
			if !ok || len(f.byTown[k]) > 0 || f.isRoad(w, i+n) {
				continue
			}
			before, after := w[:i], w[i+n:]
			for len(after) > 0 && (after[0] == "lga" || after[0] == "local" || after[0] == "government" || after[0] == "area" || after[0] == "council") {
				after = after[1:]
			}
			// "Oredo Guest House": only what stands as a place is one
			if !(len(before) > 0 && (into[before[len(before)-1]] || besideWords[before[len(before)-1]])) && !idle(append(append([]string{}, before...), after...)) {
				continue
			}
			state := plain(stateWord(x.State))
			if len(after) >= len(state) && strings.Join(after[:len(state)], " ") == strings.Join(state, " ") { // "Oredo Edo"
				after = after[len(state):]
			} else if t := plain(x.Town); len(t) > 0 && len(after) >= len(t) && strings.Join(after[:len(t)], " ") == strings.Join(t, " ") { // "airport Owerri"
				after = after[len(t):]
			} else if s, t := f.placeOf(after[:min(1, len(after))]); s > 0 || len(t) > 0 { // another place: leave it to the rest
				continue
			}
			p.Inside = x
			out := append([]string{}, before...)
			if len(out) == 0 || !into[out[len(out)-1]] {
				out = append(out, "in")
			}
			if x.Town != "" {
				out = append(out, plain(x.Town)...)
			}
			return append(append(out, state...), after...)
		}
	}
	// "Ikeja local government"
	for i, x := range w {
		if x == "local" && i > 0 && i+1 < len(w) && w[i+1] == "government" {
			end := i + 2
			if end < len(w) && (w[end] == "area" || w[end] == "council") {
				end++
			}
			return append(append([]string{}, w[:i]...), w[end:]...)
		}
	}
	return w
}

func stateWord(s string) string {
	if s == "FCT" {
		return "abuja"
	}
	return s
}

// vague is the kind of place asked to be near when none is named: "close to a
// university".
func vague(w []string) string {
	for i, x := range w {
		if !besideWords[x] {
			continue
		}
		kind := ""
		for _, y := range w[i+1:] {
			switch y {
			case "airport", "university", "hospital", "market", "stadium", "mall":
				kind = y
			default:
				if !quiet[y] && y != "teaching" && y != "shopping" && y != "main" {
					return ""
				}
			}
		}
		return kind
	}
	return ""
}
