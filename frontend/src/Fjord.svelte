<svg class="fjord" viewBox="0 0 600 220" preserveAspectRatio="xMaxYMid slice" aria-hidden="true">
  <defs>
    <linearGradient id="sky" x2="0" y2="1"><stop stop-color="#3e5271"/><stop offset="1" stop-color="#8fbcbb"/></linearGradient>
    <linearGradient id="veil"><stop stop-color="#35435c"/><stop offset="1" stop-color="#35435c" stop-opacity="0"/></linearGradient>
    <pattern id="mist" width="37" height="9" patternUnits="userSpaceOnUse"><path d="M2 3h18m6 4h7" stroke="#d8dee9" opacity=".23"/></pattern>
  </defs>
  <path fill="url(#sky)" d="M0 0h600v220H0z"/>
  <circle fill="#ebcb8b" cx="468" cy="66" r="33"/>
  <path d="M294 56h93m-52-6h30m87 27h87m-64 5h20" stroke="#d8dee9" opacity=".55"/>
  <path d="M110 157 223 82l40 19 74-66 23 23 12-3 56 48 16-8 67 39 89-6v52H110" fill="#647f9d"/>
  <path d="m278 88 59-53 23 23 12-3 36 31-34-15 6 14-32-21-3 16-10-19-22 28 6-19z" fill="#d8dee9"/>
  <path d="m337 35-2 26-24 38-26 12 26-32-33 19z" fill="#aabfd4"/>
  <path d="M50 171 236 106l35 10 69-23 46 23 17-4 45 34 27-17 31 9 65-84 29 16v101z" fill="#475e7d"/>
  <path d="m510 134 61-80 29 16v27l-26-25-1 17-10-4-29 39 3-16z" fill="#b8ccdb"/>
  <path d="M0 154h600v66H0z" fill="#81a1c1"/><path d="M0 155h600v65H0z" fill="url(#mist)"/>
  <path d="M210 154h218l-90 18-26-6-80 22zM490 154h110v36z" fill="#587491"/>
  <path d="M0 150 219 91l42 28 25-8 50 27 53 19-95 4 32 14L0 212z" fill="#364962"/>
  <path d="m600 103-47 14-30 25-50 19 127 5zM600 181l-58 1-32 9-104 14-31 15h225z" fill="#2b3b52"/>
  <path d="M428 166h43m-26 6h18m-74 14h57m-70 7h24" stroke="#d8dee9" opacity=".6"/>
  {#each [529,541,555,562,575,589,598] as x,i}
    <path transform={`translate(${x} ${192-i*2}) scale(${[.52,.72,.45,.95,.8,1.25,.66][i]})`} fill="#29394e" d="M0-65-9-37h4l-9 19h6L-18 0h36L8-18h6L5-37h4z"/>
  {/each}
  <path d="M0 0h390v220H0z" fill="url(#veil)"/>
</svg>
