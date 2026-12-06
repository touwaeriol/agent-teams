package roles

// Looks are the built-in outfit/accessory keys and colours for role avatars (Team page, role validation).
type Looks struct {
	Outfits     []string
	Accessories []string
	Colors      []string
	Hair        []string
	Defaults    map[string]LookDefault // by role, tier or "*"
}

// LookDefault is one entry of looks.Defaults.
type LookDefault struct {
	Color     string  `json:"color"`
	Outfit    string  `json:"outfit"`
	Accessory string  `json:"accessory"`
	Hair      *string `json:"hair"`
}

// DefaultLooks returns the built-in character look palette and defaults.
func DefaultLooks() Looks {
	darkHair := "#3B2A20"
	inkHair := "#1F1E1C"
	return Looks{
		Outfits:     []string{"coat", "hoodie", "suit", "tee"},
		Accessories: []string{"cap", "glasses", "headset", "none"},
		Colors:      []string{"#4C7BD0", "#3F8F6B", "#C8622A", "#7A4FD1", "#B7413E", "#2F8F9D", "#C79A1E", "#4A4843"},
		Hair:        []string{"#3B2A20", "#6B4A2E", "#1F1E1C", "#8A5A36", "#B07A3E", "#5A3A2A"},
		Defaults: map[string]LookDefault{
			"coordinator": {Color: "#7A4FD1", Outfit: "hoodie", Accessory: "headset", Hair: &darkHair},
			"lead":        {Color: "#C8622A", Outfit: "suit", Accessory: "none", Hair: &darkHair},
			"dev":         {Color: "#4C7BD0", Outfit: "tee", Accessory: "none"},
			"qa":          {Color: "#3F8F6B", Outfit: "coat", Accessory: "glasses"},
			"review":      {Color: "#4A4843", Outfit: "suit", Accessory: "glasses", Hair: &inkHair},
			"decision":    {Color: "#4A4843", Outfit: "suit", Accessory: "glasses", Hair: &inkHair},
			"*":           {Color: "#4A4843", Outfit: "tee", Accessory: "none"},
		},
	}
}
