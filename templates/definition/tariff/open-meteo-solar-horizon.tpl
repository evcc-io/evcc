{{- define "open-meteo-solar-horizon" -}}
def rad: 0.017453292519943295; # pi / 180

# US Naval Observatory, days since J2000.0 (https://aa.usno.navy.mil/faq/sun_approx)
def solar_position($time; $latitude; $longitude):
  (($time - 946728000) / 86400) as $days
  | ((357.529 + 0.98560028 * $days) * rad) as $anomaly
  | (280.459 + 0.98564736 * $days) as $meanLongitude
  | (($meanLongitude + 1.915 * ($anomaly | sin) + 0.020 * (2 * $anomaly | sin)) * rad) as $ecliptic
  | ((23.439 - 0.00000036 * $days) * rad) as $obliquity
  | atan2(($obliquity | cos) * ($ecliptic | sin); ($ecliptic | cos)) as $rightAscension
  | (($obliquity | sin) * ($ecliptic | sin) | asin) as $declination
  | ((($time % 86400) / 240 - 180 + $longitude + $meanLongitude) * rad - $rightAscension) as $hourAngle
  | ($latitude * rad) as $lat
  | (($declination | cos) * ($hourAngle | cos)) as $x
  | (-($declination | cos) * ($hourAngle | sin)) as $east
  | (($declination | sin) * ($lat | cos) - $x * ($lat | sin)) as $north
  | (($declination | sin) * ($lat | sin) + $x * ($lat | cos)) as $up
  | {azimuth: fmod(atan2($east; $north) / rad + 360; 360),
     elevation: atan2($up; hypot($east; $north)) / rad};

def horizon_elevation($horizon; $azimuth):
  # PVGIS exports 48 directions with north repeated at -180° and +180°.
  ($horizon | if length == 49 and .[0] == .[-1] then 48 else length end) as $n
  | ($azimuth * $n / 360) as $position
  | ($position | floor) as $i
  | $horizon[$i % $n] as $start
  | $start + ($position - $i) * ($horizon[($i + 1) % $n] - $start);

def shaded_irradiance($dni; $horizon; $sun; $tilt; $azimuth):
  if ($dni | isfinite) and $dni > 0 and $sun.elevation <= horizon_elevation($horizon; $sun.azimuth) then
    ($sun.elevation * rad) as $elevation
    | ($tilt * rad) as $tilt
    | (($elevation | sin) * ($tilt | cos)
       + ($elevation | cos) * ($tilt | sin) * (($sun.azimuth - $azimuth) * rad | cos)) as $cosTheta
    | [0, . - $dni * ([0, $cosTheta] | max)] | max
  else . end;
{{- end -}}
