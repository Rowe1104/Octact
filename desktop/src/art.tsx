export function Illustration({ share = false }: { share?: boolean }) {
  return (
    <svg className="scene" viewBox="0 0 202 128" aria-hidden="true" fill="none">
      {Array.from({ length: 25 }, (_, i) => (
        <circle
          key={i}
          cx={(i % 5) * 8 + 5}
          cy={Math.floor(i / 5) * 8 + 20}
          r="1.35"
          fill={share ? "#46b5a5" : "#5c8de5"}
          opacity=".38"
        />
      ))}
      {share ? (
        <g>
          <path
            d="M4 79h19a10 10 0 0 0 10-10v-3a10 10 0 0 1 10-10h134a8 8 0 0 0 8-8V33"
            stroke="#53c2b1"
            strokeWidth="2"
            strokeDasharray="4 5"
          />
          <circle cx="6" cy="79" r="4.5" fill="#62cab5" />
          <circle cx="185" cy="29" r="5.5" fill="#41b99f" />
          <ellipse
            cx="103"
            cy="107"
            rx="71"
            ry="5.2"
            fill="#048376"
            opacity=".12"
          />
          <path d="M53 29q0-7 7-7h92q7 0 7 7v64H53Z" fill="#195269" />
          <rect x="58" y="27" width="96" height="64" rx="3.2" fill="#b6edeb" />
          <path
            d="M58 74c21-23 39-21 57-14 15 6 26 6 39-11v41H58Z"
            fill="#65d2c7"
          />
          <path d="M58 85c21-8 49-34 70-39q14-4 26-4v49H58Z" fill="#2ab8b4" />
          <path d="M58 86q23 4 45-6 29-15 51-14v25H58Z" fill="#148e99" />
          <path d="M52 91h107l18 9H33Z" fill="#76bcb8" />
          <path d="M33 100h144q0 6-9 6H42q-9 0-9-6Z" fill="#236c79" />
          <path d="M87 100h37l-3 3H90Z" fill="#abd6dc" />
          <path
            d="M64 45q-11 8-32 11v18q0 24 32 39 31-15 31-39V56q-19-3-31-11Z"
            fill="#0b937f"
            stroke="var(--mint)"
            strokeWidth="4"
            strokeLinejoin="round"
          />
          <path d="M64 48q-13 8-30 10v15q0 23 30 37Z" fill="#19b397" />
          <path
            d="m51 77 9 9 18-19"
            stroke="white"
            strokeWidth="5.4"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
          <path
            d="M131 15q1.5-4 5 0l14 13q4 4-1 5h-7v10h-17V33h-7q-5-1-1-5Z"
            fill="#fff"
            stroke="#46b9aa"
            strokeWidth="2.8"
            strokeLinejoin="round"
          />
        </g>
      ) : (
        <g>
          <ellipse
            cx="108"
            cy="107"
            rx="65"
            ry="5"
            fill="#326cdb"
            opacity=".12"
          />
          <path
            d="M4 76h16q8 0 8-8V58q0-8 9-8h33m80-14h19q16 0 16 12v15"
            stroke="#70a0ee"
            strokeDasharray="4 5"
            strokeWidth="2"
          />
          <circle cx="5" cy="76" r="4.4" fill="#73abff" />
          <circle cx="185" cy="66" r="5" fill="#5984db" />
          <path d="M91 82h24l3 20H88Z" fill="#6997e2" />
          <rect x="72" y="101" width="62" height="6" rx="3" fill="#3465b6" />
          <rect x="38" y="21" width="129" height="70" rx="8" fill="#244b86" />
          <rect x="43" y="26" width="119" height="60" rx="4" fill="#badcff" />
          <path
            d="M43 69C66 37 110 61 136 42q13-9 26-9v49q0 4-4 4H47q-4 0-4-4Z"
            fill="#73b2ff"
          />
          <path
            d="M43 68q31 10 62-11c24-16 33-22 57-20v45q0 4-4 4H47q-4 0-4-4Z"
            fill="#428bfa"
          />
          <path
            d="M47 86q20-5 56-33 28-22 59-16v13q-21-5-42 13-16 14-18 23Z"
            fill="#2162d5"
          />
          <path d="M99 86q23-36 63-36v32q0 4-4 4Z" fill="#2d74ea" />
          <path d="M137 86q6-18 25-22v18q0 4-4 4Z" fill="#205ac8" />
          <path
            d="M62 37l24 8-10 4-5 11Z"
            fill="#fff"
            stroke="#2e62c8"
            strokeWidth="2.5"
            strokeLinejoin="round"
          />
          <rect
            x="132"
            y="61"
            width="49"
            height="48"
            rx="15"
            fill="#2660cf"
            stroke="var(--cool)"
            strokeWidth="4"
          />
          <path
            d="M149 84l-4 4a6.2 6.2 0 0 0 8.8 8.8l5-5M164 86l4-4a6.2 6.2 0 0 0-8.8-8.8l-5 5M151 90l11-10"
            stroke="white"
            strokeWidth="3.7"
            strokeLinecap="round"
          />
        </g>
      )}
    </svg>
  );
}
export function Device({ local = false }: { local?: boolean }) {
  return (
    <svg
      className="deviceart"
      viewBox="0 0 80 60"
      fill="none"
      aria-hidden="true"
    >
      <ellipse cx="40" cy="55" rx="34" ry="2" fill="#63769c" opacity=".16" />
      <g transform={local ? "translate(6 8) scale(.85 .95)" : undefined}>
        <path d="M34 42h12l2 11H32Z" fill="#aebcce" />
        <rect x="25" y="52" width="30" height="3" rx="1.5" fill="#8395ad" />
        <rect x="4" y="4" width="72" height="42" rx="4.5" fill="#24344c" />
        <svg x="7" y="7" width="66" height="36" viewBox="0 0 66 36">
          {local ? (
            <g>
              <rect width="66" height="36" fill="#ffd4a8" />
              <circle cx="45" cy="15" r="9" fill="#ffedca" />
              <path d="M0 5q10 1 20 10T66 8v28H0Z" fill="#ff9c61" />
              <path d="M0 13q12-4 33 6T66 13v23H0Z" fill="#ff6941" />
              <path d="M0 34Q40 28 66 13v23H0Z" fill="#a64260" />
              <path d="M0 33Q30 27 66 35v2H0Z" fill="#6f374f" />
            </g>
          ) : (
            <g>
              <rect width="66" height="36" fill="#a7ddff" />
              <path d="M0 32Q8 20 25 17T47 0h20v36H0Z" fill="#68aaff" />
              <path d="M0 11q12 25 36 6T66 8v28H0Z" fill="#3985f8" />
              <path d="M0 27q24 7 39-9T66 9v27H0Z" fill="#194eda" />
              <path d="M10 36Q25 31 36 20T66 13v23Z" fill="#1236a9" />
              <path d="M31 36Q52 3 68 21v15Z" fill="#285dde" />
            </g>
          )}
        </svg>
      </g>
      {local && (
        <g>
          <path d="M9 50h62l8 2q-1 4-6 4H7q-5 0-6-4Z" fill="#96a6bc" />
          <rect x="1" y="50" width="78" height="3" rx="1" fill="#d7e0ec" />
          <path d="M33 50h14l-2 2H35Z" fill="#8191a6" />
        </g>
      )}
    </svg>
  );
}
