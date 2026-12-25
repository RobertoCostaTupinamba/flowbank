import type { ComponentProps } from 'react'

// --focus troca a cor do anel sobre o topo roxo (Layout).
export const focusRing =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-(--focus,var(--color-brand))'

export const buttonBase = `inline-flex min-h-12 items-center justify-center rounded-full px-6 py-2 font-bold disabled:cursor-not-allowed disabled:bg-brand-soft disabled:text-muted ${focusRing}`

export const variants = {
  primary: 'bg-brand text-white hover:bg-brand-dark',
  secondary: 'border-2 border-brand bg-white text-brand hover:bg-brand-soft',
}

export function Button({
  variant = 'primary',
  type = 'button',
  className = '',
  ...props
}: ComponentProps<'button'> & { variant?: keyof typeof variants }) {
  return <button type={type} className={`${buttonBase} ${variants[variant]} ${className}`} {...props} />
}
