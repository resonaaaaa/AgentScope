// Isometric network illustration. All shapes are decorative, independent of task data.
export function RuntimeArt() {
  return (
    <svg className="runtime-art" viewBox="0 0 480 230" fill="none" aria-hidden>
      <defs>
        <linearGradient id="plate" x2="1" y2="1">
          <stop stopColor="#9e92ff" />
          <stop offset=".52" stopColor="#6259e2" />
          <stop offset="1" stopColor="#4336ae" />
        </linearGradient>
        <linearGradient id="side">
          <stop stopColor="#5147a8" />
          <stop offset=".5" stopColor="#7660ff" />
          <stop offset=".51" stopColor="#302685" />
          <stop offset="1" stopColor="#423cae" />
        </linearGradient>
        <linearGradient id="glass" x2=".8" y2="1">
          <stop stopColor="#aba2ff" stopOpacity=".65" />
          <stop offset="1" stopColor="#4842e9" stopOpacity=".25" />
        </linearGradient>
        <radialGradient id="glow">
          <stop stopColor="#8071ff" stopOpacity=".65" />
          <stop offset="1" stopColor="#5b49eb" stopOpacity="0" />
        </radialGradient>
        <pattern id="mesh" width="80" height="40" patternUnits="userSpaceOnUse">
          <path d="M0 20 40 0 80 20 40 40Z" stroke="currentColor" strokeWidth=".7" opacity=".23" />
        </pattern>
        <g id="layer">
          <path
            d="M-75 0v13q0 4 6 7L-9 50q9 4 18 0l60-30q6-3 6-7V0"
            fill="url(#side)"
            stroke="#9791ff"
          />
          <path
            d="M-69-6-9-36q9-4 18 0L69-6q12 6 0 12L9 36q-9 4-18 0L-69 6q-12-6 0-12Z"
            fill="url(#plate)"
            stroke="#c5c0ff"
            strokeWidth="1.3"
          />
          <path d="M-59 17l18 9" stroke="#e4dfff" strokeWidth="2.4" strokeLinecap="round" />
          {[0, 6, 12].map((x) => (
            <circle key={x} cx={46 + x} cy={23 - x / 2} r="1.6" fill="#b8caff" />
          ))}
        </g>
        <g id="terminal">
          <path d="M-14 0v5L0 12l14-7V0" fill="#444090" stroke="#827aff" />
          <path d="M-14 0 0-7 14 0 0 7Z" stroke="#b3abff" fill="#7266da" />
          <circle r="3" fill="#e5e0ff" />
        </g>
      </defs>
      <path d="M0 0h480v230H0z" fill="url(#mesh)" />
      <ellipse cx="258" cy="135" rx="184" ry="115" fill="url(#glow)" />
      <g stroke="currentColor" strokeWidth="1.2">
        <path d="m27 182 83-42v-20l47-24 95 47 125-62v-25l62-31M64 56l88 44M306 162l70 35 73-36M247 166l-94 47M325 104l106 53" />
        <path d="m96 194 81-40v-21l52-26m61 44 110-55 68 34" strokeDasharray="4 5" />
      </g>
      {[
        [62, 55],
        [109, 139],
        [154, 98],
        [378, 55],
        [432, 157],
        [376, 197],
        [155, 212],
      ].map(([x, y]) => (
        <use key={x} href="#terminal" x={x} y={y} />
      ))}
      <g transform="translate(258 72)">
        <use href="#layer" y="64" />
        <use href="#layer" y="32" />
        <use href="#layer" />
        <path
          d="M-69-6-9-36q9-4 18 0L69-6q12 6 0 12L9 36q-9 4-18 0L-69 6q-12-6 0-12Z"
          fill="url(#glass)"
        />
        <path d="M-32-2 0-18 32-2 0 14Z" fill="#eceaff" />
        <path d="m-32 6 7-3L0 16 25 3l7 3-32 16Z" fill="#cec8ff" />
      </g>
    </svg>
  )
}
