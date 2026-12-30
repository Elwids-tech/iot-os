package entities

// Icons are the icons an entity can carry, by the names the contract lists. The portal
// draws each one; a name it does not know falls back to the icon of the entity's type.
var Icons = []string{
	// Places.
	"map-pin", "globe", "map", "flag", "landmark", "tent", "trees", "mountain", "milestone",
	// Buildings.
	"buildings", "building", "house", "warehouse", "factory", "store", "hospital", "school", "hotel",
	// Rooms and areas.
	"floors", "door", "zone", "area", "sofa", "bed", "bath", "kitchen", "cafe", "meeting", "shelves", "parking", "gym",
	// Production.
	"line", "cog", "wrench", "hammer", "drill", "robot", "gauge", "tank", "flask", "forklift", "package", "boxes", "container", "scale", "scissors", "shirt", "printer", "pickaxe",
	// Power.
	"zap", "plug", "generator", "battery", "utility-pole", "wind", "sun", "light", "fuel", "flame", "circuit", "cable", "switch",
	// Cold, heat and air.
	"snowflake", "fridge", "thermometer", "fan", "heater", "air-vent", "oven", "microwave", "washing-machine",
	// Water and farming.
	"droplet", "droplets", "waves", "shower", "sprout", "wheat", "tractor", "fish", "leaf", "beef", "milk", "egg",
	// Transport.
	"truck", "car", "bus", "train", "ship", "plane", "bike", "anchor",
	// Other.
	"users", "shield", "lock", "star", "tag", "box", "network", "server", "chip", "antenna", "camera", "monitor", "speaker", "health", "bin",
}
