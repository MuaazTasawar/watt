# Models

Four models, all in Go and in this repository. Each is a pure function over its inputs, so it can be tested without a database.

## Solar output

`internal/forecast/solar.go`

For every hour, at its midpoint:

1. **Sun position** from the NOAA equations.
2. **Light on the tilted panel** (isotropic sky model): direct light times the cosine of the angle of incidence, plus the visible share of the sky, plus light reflected from the ground (20%).
3. **Cell temperature**: air temperature plus light × 25/800. Output drops 0.4% per °C above 25 °C.
4. **AC power**: capacity × light × temperature factor × 0.86 for system losses, limited by the inverter.

Then it is multiplied by a **correction learned from the home**: measured divided by modelled energy over the last 28 days, pulled toward 1 while data is scarce:

```text
global = (measured + 5 kWh) / (modelled + 5 kWh)
band   = (measured_band + 2 kWh × global) / (modelled_band + 2 kWh)
```

There are three bands of sun height (below 15°, 15–35°, above 35°), because a water tank or a neighbour's wall shades panels only at low sun. Hours are left out when the output says nothing about the panels: battery full without export, inverter at its limit, or too few readings.

A correction above 1.25 or below 0.6 produces a warning: the panel size was probably entered wrong, or something is shaded, dirty or broken.

The likely range (10th to 90th percentile) widens with cloud cover. Its width is a rule of thumb, not fitted to data.

## Household usage

`internal/forecast/load.go`, `ridge.go`

Ridge regression on standardised features, solved by Cholesky factorisation:

| Features | Captures |
|---|---|
| Three sine/cosine pairs over the day | Daily rhythm |
| Saturday, Sunday | Weekends |
| Degrees above 24 °C and below 16 °C | Cooling and heating |
| Cooling × time of day | Air conditioning runs mostly in the afternoon and evening |
| Same hour last week, mean of the last week | Habits and level |

Each training row uses only what was known before its hour. With less than 3 days of data the hourly average is used; with less than one day, a typical profile. Hours without grid power are left out, because usage was limited, not chosen.

## Power cuts

`internal/outage/predictor.go`

Load-shedding follows schedules that repeat by hour and weekday but change every few weeks. A single home sees each hour of the week only four times a month, so every level borrows from the one above it:

```text
area rate      r    = (outages + 0.12 × 24) / (hours + 24)
hour of day    p_h  = (outages_h + 8 r)     / (hours_h + 8)
hour of week   p_k  = (outages_k + 4 p_h)   / (hours_k + 4)
```

Observations lose weight with age (factor e every 14 days). They come from all homes in the same cell of about 5 km, widened to the eight cells around it when fewer than three homes report.

A live outage adds `exp(-t / typical duration)`: it says a lot about the next hour and nothing about tomorrow.

Detection needs two readings in a row, so a brief voltage dip is not an outage.

## Battery plan

`internal/optimizer/dp.go`

State: battery charge in 100 steps. For each hour *i* and level *s*, from the end backwards:

```text
V[i][s] = min over s' of (1-p) × ( cost(s → s') + V[i+1][s'] )
        +                  p   × ( outage(s)    + V[i+1][s_down] )
```

- **Grid up** (probability 1-p): the plan's action applies. Cost is the import price or export credit, plus battery wear per kWh moved.
- **Grid down** (probability p): the inverter runs the house from solar and battery whatever the plan says. The battery drops to `s_down`, and energy it can't supply costs the *price of a power cut*, which the user can set.
- Charging and discharging each lose the square root of the round-trip efficiency.
- Energy left at the end is worth 90% of the average import price, so the plan neither hoards nor empties the battery.
- The plan leaves the inverter's normal mode only if that gains at least Rs 0.50. Near-ties would cause pointless commands, and normal mode copes better with a wrong forecast.

The savings shown compare this with normal mode **under the same model**, power cuts included.

**What it simplifies:** outages are independent from one hour to the next, and the forecast is taken as its middle value.

## How they are checked

| Claim | Test |
|---|---|
| Sun height at the summer solstice in Lahore | Within 0.7° of the textbook 81.9° |
| Hot panels make less; tilted ones beat flat ones in winter | Direct comparison |
| Shading at low sun is learned separately | 40% output below 15° does not change the factor at high sun |
| Regression | Recovers known coefficients to 10⁻⁶ |
| Usage model | Under 12% error on two held-out days of synthetic data, and reacts to heat |
| A daily 6–8 pm outage is learned | Over 85% at 6 pm, under 5% at 10 am |
| One outage does not make an hour certain | Stays below 50% |
| Reserve before likely outages | Covers 3 kWh, without exceeding 50% |
| Never worse than normal mode | In every test scenario |

These show that the models do what they should. They do not show how accurate they are in a real home; `GET /homes/{id}/forecast/accuracy` measures that once there is one.
