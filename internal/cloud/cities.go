package cloud

// City centres from GeoNames NG, CC BY 4.0, https://www.geonames.org/
type cityPoint struct {
	State, City string
	Lat, Lng    float64
}

var cities = []cityPoint{
	{"Abia", "Umuahia", 5.52491, 7.49461},
	{"Abia", "Aba", 5.10658, 7.36667},
	{"Adamawa", "Yola", 9.20839, 12.48146},
	{"Akwa Ibom", "Uyo", 5.05127, 7.9335},
	{"Anambra", "Awka", 6.21269, 7.07199},
	{"Anambra", "Onitsha", 6.14978, 6.78569},
	{"Bauchi", "Bauchi", 10.31032, 9.84388},
	{"Bayelsa", "Yenagoa", 4.92675, 6.26764},
	{"Benue", "Makurdi", 7.73375, 8.52139},
	{"Borno", "Maiduguri", 11.84692, 13.15712},
	{"Cross River", "Calabar", 4.95893, 8.32695},
	{"Delta", "Asaba", 6.19824, 6.73187},
	{"Delta", "Warri", 5.51737, 5.75006},
	{"Ebonyi", "Abakaliki", 6.32485, 8.11368},
	{"Edo", "Benin City", 6.33815, 5.62575},
	{"Ekiti", "Ado-Ekiti", 7.62329, 5.22087},
	{"Enugu", "Enugu", 6.44132, 7.49883},
	{"FCT", "Abuja", 9.05785, 7.49508},
	{"Gombe", "Gombe", 10.28969, 11.16729},
	{"Imo", "Owerri", 5.48363, 7.03325},
	{"Jigawa", "Dutse", 11.75618, 9.33896},
	{"Kaduna", "Kaduna", 10.52641, 7.43879},
	{"Kaduna", "Zaria", 11.11128, 7.7227},
	{"Kano", "Kano", 12.00012, 8.51672},
	{"Katsina", "Katsina", 12.99082, 7.60177},
	{"Kebbi", "Birnin Kebbi", 12.45389, 4.1975},
	{"Kogi", "Lokoja", 7.79688, 6.74048},
	{"Kwara", "Ilorin", 8.49664, 4.54214},
	{"Lagos", "Ikeja", 6.59651, 3.34205},
	{"Lagos", "Lagos", 6.45407, 3.39467},
	{"Lagos", "Lekki", 6.44632, 3.47717},
	{"Nasarawa", "Lafia", 8.4939, 8.51532},
	{"Niger", "Minna", 9.61524, 6.54776},
	{"Ogun", "Abeokuta", 7.15571, 3.34509},
	{"Ogun", "Ijebu Ode", 6.81944, 3.91731},
	{"Ondo", "Akure", 7.25256, 5.19312},
	{"Osun", "Osogbo", 7.77104, 4.55698},
	{"Oyo", "Ibadan", 7.37756, 3.90591},
	{"Plateau", "Jos", 9.92849, 8.89212},
	{"Rivers", "Port Harcourt", 4.77742, 7.0134},
	{"Sokoto", "Sokoto", 13.06269, 5.24322},
	{"Taraba", "Jalingo", 8.89367, 11.3596},
	{"Yobe", "Damaturu", 11.74697, 11.96083},
	{"Zamfara", "Gusau", 12.17024, 6.66412},
}
var states = func() map[string]bool {
	m := map[string]bool{}
	for _, p := range cities {
		m[p.State] = true
	}
	return m
}()
