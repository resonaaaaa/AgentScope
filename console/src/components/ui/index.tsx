import { useLocale } from '@/i18n'
import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import {
  Dialog as Modal,
  DropdownMenu as Menu,
  Tabs as Tab,
  Tooltip as Tip,
  Separator as Line,
} from 'radix-ui'
import { LoaderCircle, X } from 'lucide-react'
import { Toaster, toast } from 'sonner'
import { cn } from '@/lib/utils'

const buttonVariants = cva('button', {
  variants: {
    variant: { default: 'primary', outline: 'outline-btn', ghost: 'ghost' },
    size: { default: '', icon: 'square' },
  },
  defaultVariants: { variant: 'default', size: 'default' },
})
type ButtonProps = React.ComponentProps<'button'> &
  VariantProps<typeof buttonVariants> & { busy?: boolean }
export function Button({
  className,
  variant,
  size,
  busy,
  disabled,
  children,
  ...props
}: ButtonProps) {
  return (
    <button
      type="button"
      className={cn(buttonVariants({ variant, size }), className)}
      disabled={disabled || busy}
      aria-busy={busy}
      {...props}
    >
      {busy && <LoaderCircle aria-hidden className="animate-spin" />}
      {children}
    </button>
  )
}
export function Input({ className, ...props }: React.ComponentProps<'input'>) {
  return <input className={cn('field', className)} {...props} />
}
export function Select({ className, ...props }: React.ComponentProps<'select'>) {
  return <select className={cn('field', className)} {...props} />
}
export function Badge({ className, ...props }: React.ComponentProps<'span'>) {
  return <span className={cn('badge', className)} {...props} />
}
export function Card({ className, ...props }: React.ComponentProps<'section'>) {
  return <section className={cn('card', className)} {...props} />
}
export function Table(props: React.ComponentProps<'table'>) {
  return (
    <div className="overflow-auto">
      <table {...props} />
    </div>
  )
}
export function Separator() {
  return <Line.Root className="separator" />
}
export function Skeleton({ className, ...props }: React.ComponentProps<'div'>) {
  return <div aria-hidden className={cn('skeleton animate-pulse', className)} {...props} />
}
export function Alert({ className, ...props }: React.ComponentProps<'div'>) {
  return <div role="alert" className={cn('alert', className)} {...props} />
}
export const Tabs = Tab
export const DropdownMenu = Menu
export const Dialog = Modal
export function DialogContent({
  children,
  className,
  ...props
}: React.ComponentProps<typeof Modal.Content>) {
  const { tr } = useLocale()
  return (
    <Modal.Portal>
      <Modal.Overlay className="backdrop" />
      <Modal.Content className={cn('dialog', className)} {...props}>
        {children}
        <Modal.Close asChild>
          <Button
            variant="ghost"
            size="icon"
            aria-label={tr('Close')}
            className="absolute top-3 right-3"
          >
            <X />
          </Button>
        </Modal.Close>
      </Modal.Content>
    </Modal.Portal>
  )
}
export function Tooltip({ label, children }: { label: string; children: React.ReactElement }) {
  return (
    <Tip.Root>
      <Tip.Trigger asChild>{children}</Tip.Trigger>
      <Tip.Portal>
        <Tip.Content sideOffset={6} className="tooltip">
          {label}
        </Tip.Content>
      </Tip.Portal>
    </Tip.Root>
  )
}
export const TooltipProvider = Tip.Provider
export { Toaster, toast }
