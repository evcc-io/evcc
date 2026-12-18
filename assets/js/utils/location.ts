import axios from "axios";
import type { ServiceOption } from "@/types/evcc";

export interface Location {
  lat: number;
  lon: number;
}

// distance in m up to which a vehicle counts as being at the site, same as the backend
export const SITE_RADIUS = 100;

// license text, not translated
export const OSM_ATTRIBUTION = "© OpenStreetMap contributors";

const PHOTON_URL = "https://photon.komoot.io/api/";
export const SEARCH_PROVIDER = "[Photon](https://photon.komoot.io)";
// languages the public Photon instance supports
const PHOTON_LANGUAGES = ["de", "en", "fr"];
const TILE_URL = "https://tile.openstreetmap.org/{z}/{x}/{y}.png";
const TILE_SIZE = 256;

// about 11 m, more is false precision for a home
const round = (value: number) => Math.round(value * 1e4) / 1e4;

export const formatLocation = ({ lat, lon }: Location) => `${round(lat)}, ${round(lon)}`;

// "52.5156, 13.3801", also separated by space or semicolon
export function parseLocation(text: string): Location | null {
  const match = text.trim().match(/^(-?\d+(?:\.\d+)?)[\s,;]+(-?\d+(?:\.\d+)?)$/);
  if (!match) return null;
  const lat = round(Number(match[1]));
  const lon = round(Number(match[2]));
  if (Math.abs(lat) > 90 || Math.abs(lon) > 180) return null;
  return { lat, lon };
}

interface PhotonFeature {
  geometry: { coordinates: [number, number] };
  properties: Record<string, string | undefined>;
}

export interface Place extends ServiceOption {
  location: Location;
  // ISO 3166-1 alpha-2
  country?: string;
}

const join = (parts: (string | undefined)[], separator: string) =>
  [...new Set(parts.filter(Boolean))].join(separator);

function toPlace({ geometry, properties: p }: PhotonFeature): Place {
  const street = join([p["street"] ?? p["name"], p["housenumber"]], " ");
  const city = join([p["postcode"], p["city"] ?? p["county"]], " ");
  const [lon, lat] = geometry.coordinates;
  return {
    value: join([street, city], ", "),
    label: join([p["state"], p["country"]], ", "),
    location: { lat: round(lat), lon: round(lon) },
    country: p["countrycode"]?.toUpperCase(),
  };
}

// address search by Photon, the query and the IP address of the browser leave the local network
export async function searchPlaces(
  query: string,
  locale: string,
  signal: AbortSignal
): Promise<Place[]> {
  const lang = PHOTON_LANGUAGES.find((l) => locale.startsWith(l));
  const { data } = await axios.get<{ features: PhotonFeature[] }>(PHOTON_URL, {
    params: { q: query, limit: 5, lang },
    signal,
  });
  const places = data.features.map(toPlace).filter((p) => p.value);
  // values are the option keys
  return places.filter((p, i) => places.findIndex((o) => o.value === p.value) === i);
}

export interface MapTile {
  url: string;
  left: number;
  top: number;
}

// tiles around the location, positioned in px relative to it
export function mapTiles({ lat, lon }: Location, zoom: number): MapTile[] {
  const n = 2 ** zoom;
  const rad = (lat * Math.PI) / 180;
  const x = ((lon + 180) / 360) * n;
  const y = ((1 - Math.asinh(Math.tan(rad)) / Math.PI) / 2) * n;
  const tiles: MapTile[] = [];
  for (let dy = -1; dy <= 1; dy++) {
    for (let dx = -1; dx <= 1; dx++) {
      const tx = Math.floor(x) + dx;
      const ty = Math.floor(y) + dy;
      if (ty < 0 || ty >= n) continue;
      tiles.push({
        url: TILE_URL.replace("{z}", `${zoom}`)
          .replace("{x}", `${((tx % n) + n) % n}`)
          .replace("{y}", `${ty}`),
        left: Math.round((tx - x) * TILE_SIZE),
        top: Math.round((ty - y) * TILE_SIZE),
      });
    }
  }
  return tiles;
}

// px per m at the latitude
export const mapScale = (lat: number, zoom: number) =>
  (TILE_SIZE * 2 ** zoom) / (40075016.686 * Math.cos((lat * Math.PI) / 180));
