// Picture files the kit imports; the apps' bundler turns each into its URL.
declare module "*.png" {
  const src: string
  export default src
}
