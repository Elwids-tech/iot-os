import type { ReactNode } from "react"
import type { EntityIcon, EntitySummary } from "@iot-os/api-client"
import type { IconGroup } from "@iot-os/ui/components/icon-picker"
import { IconTile } from "@iot-os/ui/components/icon-tile"
import * as I from "lucide-react"

type Drawn = { label: string; icon: typeof I.MapPin; words?: string }

/** Every icon an entity can carry, in the picker's order. The API holds the same names. */
const GROUPS: { label: string; icons: Partial<Record<EntityIcon, Drawn>> }[] = [
  {
    label: "Buildings",
    icons: {
      buildings: { label: "Site", icon: I.Building2, words: "city campus plant buildings" },
      building: { label: "Building", icon: I.Building, words: "apartment office tower" },
      factory: { label: "Factory", icon: I.Factory, words: "plant works industrial" },
      warehouse: { label: "Warehouse", icon: I.Warehouse, words: "store depot garage" },
      house: { label: "House", icon: I.House, words: "home residence" },
      store: { label: "Shop", icon: I.Store, words: "store retail outlet" },
      hospital: { label: "Hospital", icon: I.Hospital, words: "clinic" },
      school: { label: "School", icon: I.School, words: "university college" },
      hotel: { label: "Hotel", icon: I.Hotel },
      landmark: { label: "Public building", icon: I.Landmark, words: "bank museum government" },
      tent: { label: "Camp", icon: I.Tent, words: "temporary event" },
    },
  },
  {
    label: "Rooms and areas",
    icons: {
      floors: { label: "Floor", icon: I.Layers, words: "level storey" },
      door: { label: "Room", icon: I.DoorOpen, words: "door entrance" },
      zone: { label: "Zone", icon: I.LayoutGrid, words: "section" },
      area: { label: "Area", icon: I.SquareDashed, words: "region section" },
      meeting: { label: "Meeting room", icon: I.Presentation, words: "conference office" },
      kitchen: { label: "Kitchen", icon: I.Utensils, words: "restaurant canteen" },
      cafe: { label: "Café", icon: I.Coffee, words: "break pantry" },
      shelves: { label: "Shelves", icon: I.Library, words: "rack storage" },
      sofa: { label: "Lounge", icon: I.Sofa, words: "lobby living" },
      bed: { label: "Bedroom", icon: I.BedDouble, words: "ward guest" },
      bath: { label: "Bathroom", icon: I.Bath, words: "toilet washroom" },
      gym: { label: "Gym", icon: I.Dumbbell, words: "fitness" },
      parking: { label: "Parking", icon: I.SquareParking, words: "car park" },
    },
  },
  {
    label: "Production",
    icons: {
      line: { label: "Line", icon: I.Workflow, words: "production process" },
      cog: { label: "Machine", icon: I.Cog, words: "asset gear equipment" },
      robot: { label: "Robot", icon: I.Bot, words: "cell automation" },
      gauge: { label: "Meter", icon: I.Gauge, words: "pressure instrument" },
      tank: { label: "Tank", icon: I.Cylinder, words: "silo vessel cylinder" },
      flask: { label: "Laboratory", icon: I.FlaskConical, words: "chemical test" },
      wrench: { label: "Workshop", icon: I.Wrench, words: "maintenance repair" },
      hammer: { label: "Construction", icon: I.Hammer, words: "build" },
      drill: { label: "Drill", icon: I.Drill, words: "tool" },
      pickaxe: { label: "Mine", icon: I.Pickaxe, words: "quarry" },
      forklift: { label: "Forklift", icon: I.Forklift, words: "loading dock" },
      package: { label: "Packing", icon: I.Package, words: "parcel product" },
      boxes: { label: "Stock", icon: I.Boxes, words: "inventory pallets" },
      container: { label: "Container", icon: I.Container, words: "shipping" },
      scale: { label: "Weighing", icon: I.Scale, words: "balance" },
      scissors: { label: "Cutting", icon: I.Scissors, words: "sewing" },
      shirt: { label: "Textiles", icon: I.Shirt, words: "garment clothing" },
      printer: { label: "Printing", icon: I.Printer },
    },
  },
  {
    label: "Power",
    icons: {
      zap: { label: "Electricity", icon: I.Zap, words: "power substation energy" },
      "utility-pole": { label: "Feeder", icon: I.UtilityPole, words: "power line grid distribution" },
      switch: { label: "Switchgear", icon: I.ToggleRight, words: "breaker recloser" },
      circuit: { label: "Panel", icon: I.CircuitBoard, words: "transformer circuit board" },
      plug: { label: "Socket", icon: I.Plug, words: "outlet" },
      cable: { label: "Cable", icon: I.Cable, words: "wire" },
      generator: { label: "Generator", icon: I.PlugZap, words: "genset backup" },
      battery: { label: "Battery", icon: I.BatteryCharging, words: "storage ups charger" },
      sun: { label: "Solar", icon: I.Sun, words: "pv light" },
      wind: { label: "Wind", icon: I.Wind, words: "turbine air compressor" },
      fuel: { label: "Fuel", icon: I.Fuel, words: "diesel petrol gas" },
      flame: { label: "Boiler", icon: I.Flame, words: "fire heat gas steam" },
      light: { label: "Lighting", icon: I.Lightbulb, words: "lamp" },
    },
  },
  {
    label: "Cold, heat and air",
    icons: {
      snowflake: { label: "Freezer", icon: I.Snowflake, words: "cold store chiller ac" },
      fridge: { label: "Fridge", icon: I.Refrigerator, words: "refrigerator cold" },
      thermometer: { label: "Temperature", icon: I.Thermometer, words: "climate" },
      fan: { label: "Fan", icon: I.Fan, words: "ventilation cooling" },
      "air-vent": { label: "Air conditioning", icon: I.AirVent, words: "hvac ac ahu" },
      heater: { label: "Heater", icon: I.Heater, words: "radiator" },
      oven: { label: "Oven", icon: I.CookingPot, words: "furnace cooking" },
      microwave: { label: "Microwave", icon: I.Microwave },
      "washing-machine": { label: "Laundry", icon: I.WashingMachine, words: "washing dyeing" },
    },
  },
  {
    label: "Water and farming",
    icons: {
      droplet: { label: "Water", icon: I.Droplet, words: "pump leak" },
      droplets: { label: "Humidity", icon: I.Droplets, words: "irrigation" },
      waves: { label: "Pool", icon: I.Waves, words: "river sea wastewater" },
      shower: { label: "Shower", icon: I.ShowerHead, words: "sprinkler" },
      sprout: { label: "Greenhouse", icon: I.Sprout, words: "plant garden" },
      wheat: { label: "Field", icon: I.Wheat, words: "crop grain farm" },
      tractor: { label: "Farm", icon: I.Tractor, words: "agriculture" },
      leaf: { label: "Leaf", icon: I.Leaf, words: "environment green" },
      fish: { label: "Fish", icon: I.Fish, words: "aquaculture seafood" },
      beef: { label: "Meat", icon: I.Beef, words: "butcher" },
      milk: { label: "Dairy", icon: I.Milk, words: "milk" },
      egg: { label: "Poultry", icon: I.Egg, words: "eggs hatchery" },
    },
  },
  {
    label: "Outdoors and transport",
    icons: {
      "map-pin": { label: "Location", icon: I.MapPin, words: "place pin" },
      map: { label: "Region", icon: I.Map, words: "map area" },
      globe: { label: "Country", icon: I.Globe, words: "world" },
      flag: { label: "Flag", icon: I.Flag, words: "division" },
      milestone: { label: "Milestone", icon: I.Milestone, words: "road sign" },
      trees: { label: "Park", icon: I.Trees, words: "forest garden" },
      mountain: { label: "Mountain", icon: I.Mountain, words: "hill" },
      truck: { label: "Truck", icon: I.Truck, words: "fleet delivery" },
      car: { label: "Car", icon: I.Car, words: "vehicle" },
      bus: { label: "Bus", icon: I.Bus },
      train: { label: "Train", icon: I.TrainFront, words: "rail station" },
      ship: { label: "Ship", icon: I.Ship, words: "vessel" },
      anchor: { label: "Harbour", icon: I.Anchor, words: "harbor port marina" },
      plane: { label: "Airport", icon: I.Plane, words: "plane hangar" },
      bike: { label: "Bicycle", icon: I.Bike },
    },
  },
  {
    label: "Other",
    icons: {
      server: { label: "Server room", icon: I.Server, words: "data centre" },
      network: { label: "Network", icon: I.Network, words: "group hierarchy" },
      chip: { label: "Electronics", icon: I.Cpu, words: "controller chip" },
      antenna: { label: "Antenna", icon: I.RadioTower, words: "tower telecom" },
      camera: { label: "Camera", icon: I.Cctv, words: "security cctv" },
      monitor: { label: "Control room", icon: I.Monitor, words: "screen" },
      speaker: { label: "Speaker", icon: I.Speaker, words: "audio" },
      shield: { label: "Security", icon: I.ShieldCheck, words: "safety guard" },
      lock: { label: "Restricted", icon: I.Lock, words: "secure" },
      health: { label: "Health", icon: I.HeartPulse, words: "medical" },
      users: { label: "People", icon: I.Users, words: "team staff" },
      bin: { label: "Waste", icon: I.Trash2, words: "bin rubbish recycling" },
      box: { label: "Box", icon: I.Box, words: "asset" },
      tag: { label: "Tag", icon: I.Tag, words: "label" },
      star: { label: "Star", icon: I.Star, words: "favourite important" },
    },
  },
]

const drawn = new Map(GROUPS.flatMap((group) => Object.entries(group.icons)))

/** The icon a type's entities show until one is chosen; others show the plain place. */
const TYPE_ICONS: Record<string, EntityIcon> = {
  site: "buildings",
  building: "building",
  floor: "floors",
  zone: "zone",
  room: "door",
  area: "area",
  line: "line",
  cell: "robot",
  asset: "cog",
  region: "map",
  division: "flag",
  substation: "zap",
  feeder: "utility-pole",
  distribution_transformer: "circuit",
  recloser: "switch",
  ring_main_unit: "switch",
  switchgear: "switch",
  capacitor_bank: "battery",
  meter: "gauge",
}

function draw(name: string | undefined): ReactNode {
  const Icon = (name && drawn.get(name)?.icon) || I.MapPin
  return <Icon />
}

/** The icon of an entity's type: a preset's own, else an icon of the same name, else a pin. */
export const typeIcon = (typeKey: string) => draw(TYPE_ICONS[typeKey] ?? typeKey)

/** The picker's groups. */
export const entityIconGroups: IconGroup[] = GROUPS.map((group) => ({
  label: group.label,
  icons: Object.entries(group.icons).map(([value, choice]) => ({ value, label: choice.label, words: choice.words, icon: <choice.icon /> })),
}))

export const isEntityIcon = (value: string): value is EntityIcon => drawn.has(value)

/** An entity's icon in its color; the type's icon, uncolored, where none was chosen. */
export function EntityMark({ entity, size }: { entity: Pick<EntitySummary, "icon" | "color" | "type">; size?: "default" | "lg" }) {
  return (
    <IconTile color={entity.color} size={size}>
      {entity.icon && drawn.has(entity.icon) ? draw(entity.icon) : typeIcon(entity.type.key)}
    </IconTile>
  )
}
