# Plume Intelligent UI (`ui` Fenced Block) & Follow-up Syntax Guide

Use a fenced code block tagged `ui` to render interactive native desktop controls directly inside top-level assistant replies. The block is drawn as part of the text: same width, same background, no frame. A `Card` is only a titled group; skip it when the text above already says what this is. You do not need to call `ui_help` before emitting common trends, comparisons, checklists, steps, calculators, converters, quizzes, function graphs, or itineraries.

When to draw: something changes, moves, has parts that affect each other, or is worth comparing or practising. When not to: one sentence already makes it clear. One idea per picture, and the first view must make sense before anyone clicks. No emoji or symbol characters as icons. In the prose around it, name things by the label on screen ("the slope reading"), never by tag or attribute names.

## 1. Layout Components
- `<Card title="..." subtitle="...">...</Card>`: Titled group (no frame).
- `<Stack gap="8">...</Stack>`: Vertical flex layout.
- `<Row gap="8" justify="start|center|end|between" nowrap="false">...</Row>`: Horizontal wrapping layout.
- `<Grid cols="2" gap="10">...</Grid>`: Equal-width multi-column grid (1–6 cols).
- `<Tabs id="t1" default="a"><Tab id="a" label="Overview">...</Tab></Tabs>`: Switchable tab panel.
- `<Steps current={step}><Step title="Step 1" time="09:00">...</Step></Steps>`: Steps, or a timeline. `current` marks progress; leave it out for an itinerary or plan.
- `<Each items='["A","B"]' as="item" index="idx">...</Each>`: Repeat template over an array.
- `<If when={cond}>...</If>`: Conditional branch.
- `<Divider label="Optional" />`: Horizontal separator line.

## 2. Display Components
- `<Text size="xs|sm|md|lg" tone="default|muted|accent|success|warning|danger" bold="false" mono="false">...</Text>`
- `<Heading level="1|2|3">...</Heading>`
- `<Stat label="Latency" value="42" unit="ms" delta="-5ms" tone="success" />`: `delta` is a real before/after change. Leave it out otherwise, and never put an input value there.
- `<Badge label="Ready" tone="neutral|info|success|warning|danger" dot="true" />`
- `<Formula tex="y = A\\sin(\\omega x)" />`: A formula on its own line; `tex` may be an expression that joins text and values.
- `<Callout title="Note" tone="info|success|warning|danger">...</Callout>`
- `<Progress label="Build" from={done} value={count} max={100} tone="accent|success|warning|danger" />`
  - Without `value` it counts the ticked `Check`s of the block by itself.
  - When `from` is provided as an array (e.g. `done`), progress tracks `len(from) / max`.

## 3. Data Components
- `<Table title="..." columns='["Name","Value"]' rows='[["Go",120]]' compact="false" />`
  - Columns also accept objects: `{"key":"k","label":"Title","align":"left|center|right","numeric":true}`.
- `<Chart name="p" kind="bar|line|area|pie|scatter|radar" title="..." x="day" y="reqs" unit="k" data={[{"day":"Mon","reqs":12}]} />`
  - Several series: `y={["Beijing","Guangzhou"]}`, each the exact key of a data field (max 6). Keys appear in the legend, so write them in the user's language. Leave a field out where there is no value; the line breaks there.
  - Two units (sales and a rate): `kind="bar" y="sales" line="rate" unit="k" lineUnit="%"`; the line uses the right axis.
  - `stacked={true}` for parts of a total, `horizontal={true}` for rankings or long names, `highlight={[1,2]}` to pick out bars by index.
  - `kind="scatter"`: `x` and `y` are both numbers; `group="field"` colors the points; another text field names each point.
  - `kind="radar"`: one item per criterion, `y` one or more things to score, `max={10}` for the full mark.
  - Totals, shares and averages of numbers already in the chat: work them out yourself or with `<Calc>`. Do not run bash or python for them; that stops the user to approve a command.
  - Not supported: heatmap, gauge, candlestick, map. Use a Table or one of the kinds above.
  - Always put `data` as the last attribute so the chart renders progressively while streaming.
  - A named chart (`name="p"`) exposes reactive values: `p.index`, `p.label`, `p.value`, and `p.values`.

## 4. Form & Action Components
- `<State done={[]} step={0} />`: Declares initial reactive state values for the block.
- `<Calc total={price * qty} />`: Declares derived reactive values evaluated in attribute order.
- `<Input name="env" label="Environment" placeholder="..." default="staging" />`
- `<Select name="region" label="Region" options='["ap-east","us-west"]' default="ap-east" />`
- `<Choice name="mode" label="Mode" options='["canary","full"]' multiple="false" default="canary" />`
- `<Check name="packed" label="Pack clothes" />`: One item to tick, on or off. With `value="a"`, items sharing a `name` toggle `"a"` in the array state `name`.
- `<Toggle name="dryrun" label="Dry run" default="true" />`
- `<Slider name="ratio" label="Rollout" min="0" max="100" step="10" default="20" unit="%" />`: Without `default` it starts in the middle, or at 0 when the range crosses 0.
- `<Button id="go" send="Deploy to {env} ({region}) at {ratio}%" primary="true">Deploy</Button>`
  - Use `do="..."` for local state updates (e.g., `do="step = step + 1"`), or `do="reset()"` to restore initial values.
  - Clicking a `send` button sends the interpolated text as the visible user reply and attaches `<interface-values>{...}</interface-values>` for the model.
  - After sending, the button turns into "Sent" and stays locked until any form value changes.

## 5. Safe Expressions & Hard Limits (No Script / No HTML)
- Allowed expressions inside `{...}`: field paths (`a.b[0]`, `p.values`), arithmetic (`+ - * /`), comparisons (`== != < <= > >=`), logical (`&& || !`), ternary (`c ? a : b`), and pure helpers (`len`, `sum`, `avg`, `min`, `max`, `round(x,d)`, `num(x,d)`, `floor`, `ceil`, `pow`, `abs`, `range(a,b)` with both ends included, `map(list,i,expr)` (`index` counts from 0), `sqrt`, `upper`, `lower`, and `sin`, `cos`, `tan` in radians). `rad(d)` turns degrees into radians; use it only on degrees: `cos(rad(a))` for an angle slider, plain `cos(sqrt(9.8/L)*t)` for motion over time.
- Never emit raw HTML tags, `<script>`, `style`, `class`, `on*`, `href`, or arbitrary functions.
- Hard limits (exceeding limits or unsafe attributes falls back to extracted plain text/tables with source collapsed):
  - `Each`: max **200** items, or **500** for shapes inside a `Figure`
  - Total expanded nodes: max **4000** nodes
  - `Table`: max **500** rows × **30** columns
  - `Chart`: max **500** points × **6** series

## 6. Follow-up Suggestion Directive (`:followup[...]`)
- On the very last line of a top-level completed reply (only when NOT ending with a tool call), you may optionally emit one concise next-step prompt:
  `:followup[Run the full test suite and summarize the diff]`
- The directive is hidden from the rendered reply and displayed as a ghost Tab-to-fill suggestion in the composer when empty.

## 7. Quizzes
```ui
<Quiz name="js" title="JavaScript basics">
  <Question prompt="What does `typeof null` return?" options={["null","object","undefined"]} answer="B" explain="A leftover from the first JavaScript engine." />
  <Question prompt="Which of these return a new array?" options={["map","push","slice"]} answer={["map","slice"]} explain="push changes the array in place." />
  <Question prompt="A `const` object can still be changed." answer={true} explain="const only blocks reassignment." />
</Quiz>
```
- The app does the rest: it grades each answer on click, marks right and wrong, shows `explain`, keeps the score, and offers a retry at the end. Do not add a submit button, a score `Stat`, or a `Choice` for this.
- `answer`: the option's letter (`"B"`), its exact text, or an array for several correct options. Without `options`, `true`/`false` makes a true-or-false question. Every question needs an answer that is one of its options.
- `mode="exam"` only when the user wants an exam: answers stay hidden until they hand it in. `points={5}` gives a question its own weight; otherwise the total is 100.
- `prompt`, `options` and `explain` may contain inline code, fenced code (`\n~~~js\n...\n~~~`) and `$formulas$`. Do not number the questions or letter the options.

## 8. Figures
```ui
<State a={35} />
<Calc c={cos(rad(a))} s={sin(rad(a))} />
<Figure label="Unit circle" height={240} x={[-1.3,1.3]} y={[-1.3,1.3]}>
  <Circle r={1} color="gray" />
  <Line from={[c,0]} to={[c,s]} color="blue" width={3} label="sin" />
  <Point at={[c,s]} dragAngle="a" color="ink" />
</Figure>
<Slider name="a" label="Angle" min={0} max={360} unit="°" />
```
- `<Figure label x={[min,max]} y={[min,max]} height={240} axes={true} grid={true} xlabel ylabel equal play loop>`: `label` says what the picture shows. Positions use the x/y numbers, not pixels. Two figures inside a `Row` stand side by side.
- Shapes, each with optional `color`, `label`, `width`, `dash={true}`:
  - `<Curve fn="a*sin(x)" from={0} to={6.28} />` or `<Curve points={[[0,0],[1,2]]} />`. Draw any continuous path (Lissajous, spiral, orbit, trajectory) as one Curve, not as many Lines: `<Curve points={map(range(0,360), i, [sin(rad(a*i)), sin(rad(b*i))])} />`
  - `<Line from={[0,0]} to={[1,1]} />`, `<Arrow from to />`, `<Polygon points={[[0,0],[1,0],[0,1]]} fill={true} />`
  - `<Circle at={[0,0]} r={1} />`, `<Arc at={[0,0]} r={0.3} from={0} to={a} fill={true} />` (degrees)
  - `<Point at={[x0,y0]} dragX="x0" dragY="y0" />`: dragging writes back to those variables; `dragAngle="a"` writes an angle around `center`.
  - `<Label at={[1,2]} text="A" />`
  - `<Body kind="box|ball|cart|person|rocket|wall|ground|stars|blackhole" at={[0,0]} w h rotate flip power />`: box, cart, person and wall stand on `at`; ball and rocket are centred on it.
- `color`: blue, orange, green, red, purple, gray, faint, ink. Give one object one color in the picture, the sliders and the text.
- 3D: write three numbers (`at={[x,y,z]}`, x right, y up, z toward the reader) on `Body kind="ball"`, `Point`, `Line`, `Arrow` or `Curve`, and the figure becomes a lit 3D scene the user can turn by dragging. Use it for molecules, crystals, orbits and vectors. Give every shape three numbers and leave out `x`, `y`, `axes` and `grid`, which keep a figure flat; `view={[yaw,pitch]}` in degrees sets the first angle. `w` is the ball's diameter; a line between two balls takes their colors; `order={2}` draws a double bond; `power={1}` lights a ball up and `power={-1}` fades it back, so a control can point at one part. Up to 48 balls and 96 lines. Element colors: carbon ink, hydrogen white, nitrogen blue, oxygen red, sulfur yellow.
- Space: a `rocket` together with `stars` is drawn in 3D above the Earth; move `stars` down to show it climbing. `<Body kind="blackhole" w={1} />` fills the figure with a black hole whose light is bent as physics says; `w` is its mass, 0.5 to 2. Both can be turned by dragging and play with `play`.
- Motion: `play={4}` adds a play button for 4 seconds, and `t` (seconds) can be used inside the figure, also in `<Calc>` and `<If>`. It rests on the first frame until clicked. Keep every shape inside the x/y range for the whole time.
- Put several scenes in `Tabs` with the same figure height.
- Check signs and end points before you write: y grows upwards, so a thrown object falls along `h - g*x^2/(2*v0^2)`, and a ray, an arrow and a point that meet must use the same expression.
- Lens (focal length f, object at `[-u,0]` with height h): `<Calc v={u*f/(u-f)} hi={-h*v/u}/>`. Draw both rays from `[-u,h]` to the lens and on to the image tip `[v,hi]`, the parallel one through `[0,h]`, the central one straight through `[0,0]`. Choose the slider range so that `v` stays inside `x`.

## 9. Flashcards
```ui
<Flashcards name="w1" title="Words from chapter 3">
  <Flashcard front="reluctant" sub="/rɪˈlʌktənt/" pos="adj." back="不情愿的" example="She was reluctant to leave her hometown." translation="她不愿意离开家乡。" />
  <Flashcard front="thrive" sub="/θraɪv/" pos="v." back="茁壮成长" example="Few plants thrive without sunlight." translation="没有阳光，很少有植物能长得好。" />
</Flashcards>
```
- Also good for terms, dates, formulas and question-answer drills. `front` and `back` are required; every `front` must be different. `sub` is the pronunciation (IPA, pinyin, kana) or another short second line; word cards must have it. `pos` is the part of speech and `translation` translates `example` into the user's language; both are optional. Write the `front` word unchanged inside `example` so it can be highlighted.
- The app flips the card, asks "know it / don't know", counts the result and repeats the missed ones. Do not add buttons, a counter or a list of the same words.

## 10. Diagrams
```ui
<Diagram name="login" label="Sign-in flow" steps={true}>
  <Node id="open" label="Open sign-in" kind="start" note="The user enters a phone number." />
  <Node id="check" label="Code correct?" kind="decision" note="Compared with the code on the server." />
  <Node id="home" label="Home page" kind="end" note="Signed in for 30 days." />
  <Edge from="open" to="check" />
  <Edge from="check" to="home" label="yes" />
  <Edge from="check" to="open" label="no" />
</Diagram>
```
- The app places the blocks and draws the arrows; never give positions. Clicking a block highlights what it connects to and shows its `note`, so give every block a `note` of one or two plain sentences: what it does and why it is there.
- `kind`: box (default), start, end, decision, data (databases, caches, files), external. Keep `label` under about 12 characters or 3 words, and keep the picture to 4-12 blocks; split a larger system into two diagrams.
- Architecture: give every `Node` a `group` (the layer it belongs to, listed from top to bottom) and the layers become labelled bands.
- Process: `steps={true}` adds next and back buttons that follow the arrows. Give every arrow leaving a decision a `label`.
- The app picks the direction that fits; `direction="down"` forces top to bottom. `<Edge dash={true} />` marks an optional or asynchronous link.
- Messages going back and forth (sign-in, handshake, payment, API calls): `kind="sequence"`. Each party is one `Node`, each message one `Edge` in time order, `dash={true}` for replies, and an `Edge` may carry a `note`. Never make a block out of a message. The app numbers the messages.
```ui
<Diagram name="tcp" label="TCP handshake" kind="sequence" steps={true}>
  <Node id="c" label="Client" note="Opens the connection." />
  <Node id="s" label="Server" note="Listens and waits." />
  <Edge from="c" to="s" label="SYN, seq=x" note="The client enters SYN_SENT." />
  <Edge from="s" to="c" label="SYN+ACK, seq=y, ack=x+1" note="The server enters SYN_RCVD." />
  <Edge from="c" to="s" label="ACK, ack=y+1" note="Both sides are ESTABLISHED." />
</Diagram>
```
- Org charts, trees and mind maps are `Diagram` too: one `Node` per person or topic, one `Edge` per link. Never fake connectors with `Divider`, `Row` or lines of text.
- Class and ER diagrams still go in a ```mermaid block.

## 11. Weather
```ui
<Weather place="Hangzhou" time="14:00" temp={18} feels={16} text="Partly cloudy" kind="partly" humidity="Humidity 72%" wind="Northeast wind, level 3" tip="Rain after 4 pm. Take an umbrella.">
  <Day label="Today" kind="rain" high={19} low={13} hours={[[14,18,"partly"],[15,17,"cloudy"],[16,16,"rain"],[17,15,"rain"]]} />
  <Day label="Tomorrow" kind="cloudy" high={15} low={9} />
</Weather>
```
- Look the weather up first. Every number must come from what you found: leave out any attribute, hour or day you have no figure for, and never estimate or fill gaps. Without hourly figures, omit `hours`; the app then shows the daily forecast only.
- `kind`, and the third item of each hour: clear, partly, cloudy, drizzle, rain, heavy rain, thunder, snow, fog, wind. `text` is the source's own wording.
- `time` is the local time of the current reading. `hours` holds `[hour 0-23, temperature, kind]` in order. Up to 7 days, today first. Temperatures are plain numbers in one unit.
- `tip` is the one useful sentence: what to wear, whether to take an umbrella, when it changes. Say it here, not again in the reply. If the figures are old or uncertain, say so in the reply and name the source.

## 12. Common Requests
Choose by what the user will do next, then combine two or three pieces. This works for requests that are not listed, too.

| The user wants to | Combine |
| --- | --- |
| try numbers (loan, savings, dose, units, recipe servings) | `Slider`/`Input` + `Calc` + `Stat`, plus a `Chart` when the result changes over time |
| divide money or time (budget, split bill, day plan) | `Slider` + `Stat` + pie `Chart` whose `data` reads the sliders |
| go somewhere or follow a schedule | `Tabs` per day + `Steps` with `time`, then a people `Slider` that updates the cost `Table` |
| choose between options | facts known: `Table`; depends on taste: one weight `Slider` per criterion + bar `Chart` of scores + a sentence naming the winner, and show the scores you gave |
| do something in order | `Steps`; several people or branches: `Diagram` |
| get ready, not forget | `Check` + `Progress` |
| understand data they pasted | `Chart` + `Stat`, then one sentence with the finding |
| understand how something works | `Figure` + `Slider`, or `Diagram` with notes |
| practise or test themselves | `Quiz` or `Flashcards` |
| see an algorithm run (sorting, search) | write every step as an array, then step through it: see below |

- Compute inside the block. Do not call a tool or a script for arithmetic, and do not build a web page for a chart or a step-by-step demo.

```ui
<State pay={3} life={3} />
<Slider name="pay" label="Pay" min={0} max={5} step={1} />
<Slider name="life" label="Free time" min={0} max={5} step={1} />
<Calc all={max(1, pay + life)} a={round((pay * 9 + life * 4) / all, 1)} b={round((pay * 6 + life * 9) / all, 1)} />
<Chart name="s" kind="bar" x="k" y="v" height="190" data={[{k:"Big company",v:a},{k:"Stay",v:b}]} />
<Text bold={true}>{a >= b ? "The big company fits better" : "Staying fits better"}</Text>
```
```ui
<State k={0} />
<Calc steps={[{a:[5,2,4],i:[0,1],say:"5 > 2, swap"},{a:[2,5,4],i:[1,2],say:"5 > 4, swap"},{a:[2,4,5],i:[],say:"Sorted"}]} now={steps[k]} />
<Chart kind="bar" x="n" y="v" highlight={now.i} data={map(now.a, x, {n: index + 1, v: x})} />
<Text bold={true}>{now.say}</Text>
<Slider name="k" label="Step" min={0} max={2} step={1} />
```
- Prices, opening hours and other facts you did not look up are estimates: say so in the text.
