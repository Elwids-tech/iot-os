import { platformName, runtimeBrand } from "@iot-os/api-client"
import { BrandMark } from "@iot-os/ui/components/brand-mark"
import { Wordmark } from "@iot-os/ui/components/wordmark"
import { cn } from "@iot-os/ui/lib/utils"

/** A sign-in card's header: the mark, title and description centred, as in the brand's preview. */
export const signInHeader = "justify-items-center text-center"

/**
 * The brand of the address a sign-in page is opened on (spec 036): a billing account's
 * logo or name, else the platform's own wordmark in the deployment's name.
 */
export function SignInMark({ className }: { className?: string } = {}) {
  const brand = runtimeBrand()
  if (!brand) return <Wordmark name={platformName()} size="lg" className={className} />
  return (
    <BrandMark
      className={className}
      name={brand.product_name}
      logo={brand.logo ? { url: brand.logo } : null}
      logoDark={brand.logo_dark ? { url: brand.logo_dark } : null}
      size="lg"
      showName
    />
  )
}

/**
 * Under a sign-in card on a billing account's address: the small line naming the
 * platform, unless the account's plan removes it (FR-008). It links to the platform's
 * site where the deployment names one (`PLATFORM_URL`). Nothing on the platform's own
 * address. `className` widens it under a card wider than the sign-in card.
 */
export function SignInFooter({ className }: { className?: string } = {}) {
  const brand = runtimeBrand()
  if (!brand?.powered_by) return null
  // Only a web address becomes a link, whatever the page was given.
  const site = brand.powered_by_url && /^https?:\/\//i.test(brand.powered_by_url) ? brand.powered_by_url : null
  return (
    <footer data-slot="sign-in-footer" className={cn("flex w-full max-w-md justify-center px-1 text-meta text-muted-foreground", className)}>
      {site ? (
        <a
          href={site}
          target="_blank"
          rel="noreferrer"
          className="hover:text-foreground max-md:inline-flex max-md:min-h-11 max-md:items-center max-md:gap-1"
        >
          {/* The whole line is the link, for a finger; the name alone is underlined. */}
          Powered by <span className="underline underline-offset-4">{brand.powered_by}</span>
        </a>
      ) : (
        <span>Powered by {brand.powered_by}</span>
      )}
    </footer>
  )
}
