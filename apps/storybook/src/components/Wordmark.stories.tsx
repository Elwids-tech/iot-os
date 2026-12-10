import type { Meta, StoryObj } from "@storybook/react-vite"
import { Wordmark } from "@iot-os/ui/components/wordmark"

const meta: Meta<typeof Wordmark> = { title: "Components/Wordmark", component: Wordmark }
export default meta

/**
 * The platform's own name in the logo's face and shade, where no billing account's brand is
 * in effect: the platform's sign-in, password and invitation pages. The deployment names
 * the platform (`PLATFORM_NAME`); an account's logo is a BrandMark instead.
 */
export const Sizes: StoryObj = {
  render: () => (
    <dl className="grid max-w-md grid-cols-[6rem_1fr] items-center gap-y-4 text-body">
      <dt className="text-muted-foreground">Small</dt>
      <dd><Wordmark name="Northwind" size="sm" /></dd>
      <dt className="text-muted-foreground">Medium</dt>
      <dd><Wordmark name="Northwind" /></dd>
      <dt className="text-muted-foreground">Large</dt>
      <dd><Wordmark name="Northwind" size="lg" /></dd>
    </dl>
  ),
}

/** A deployment named Elwids draws the company's logo image instead, at the same three heights. */
export const CompanyLogo: StoryObj = {
  render: () => (
    <dl className="grid max-w-md grid-cols-[6rem_1fr] items-center gap-y-4 text-body">
      <dt className="text-muted-foreground">Small</dt>
      <dd><Wordmark name="Elwids" size="sm" /></dd>
      <dt className="text-muted-foreground">Medium</dt>
      <dd><Wordmark name="Elwids" /></dd>
      <dt className="text-muted-foreground">Large</dt>
      <dd><Wordmark name="Elwids" size="lg" /></dd>
    </dl>
  ),
}
