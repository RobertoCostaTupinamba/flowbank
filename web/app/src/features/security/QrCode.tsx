import QRCode from 'qrcode'

// Desenhado aqui mesmo, a partir da matriz: o segredo não sai do navegador, e a CSP não precisa de exceção.
export function QrCode({ value, label }: { value: string; label: string }) {
  const { size, data } = QRCode.create(value).modules
  const path = Array.from(data, (dark, i) => (dark ? `M${i % size} ${Math.floor(i / size)}h1v1h-1z` : '')).join('')
  const margin = 4
  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`${-margin} ${-margin} ${size + margin * 2} ${size + margin * 2}`}
      shapeRendering="crispEdges"
      className="w-full max-w-64 self-center bg-white"
    >
      <path d={path} />
    </svg>
  )
}
