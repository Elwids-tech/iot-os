import { describe, expect, it } from "vitest"
import { addressesIn, noticeAddressProblem, noticeFailureText, returnAddressProblem } from "./return-addresses"

describe("return addresses", () => {
  it("reads one on each line", () => {
    expect(addressesIn(" https://a.example.com/cb \n\nhttps://b.example.com/cb\n")).toEqual(["https://a.example.com/cb", "https://b.example.com/cb"])
  })

  it("takes https anywhere and http on the person's own machine", () => {
    expect(returnAddressProblem(["https://a.example.com/cb", "http://localhost:3000/cb", "http://127.0.0.1/cb", "http://[::1]/cb"])).toBeUndefined()
  })

  it("says what is wrong", () => {
    expect(returnAddressProblem([])).toMatch(/at least one/)
    expect(returnAddressProblem(["1", "2", "3", "4", "5", "6"])).toMatch(/at most 5/)
    expect(returnAddressProblem(["https://a.example.com/", "https://a.example.com/"])).toMatch(/once/)
    expect(returnAddressProblem(["grafana.example.com"])).toMatch(/not a full address/)
    expect(returnAddressProblem(["http://grafana.example.com/"])).toMatch(/https/)
    expect(returnAddressProblem(["https://a.example.com/#x"])).toMatch(/#/)
  })

  it("takes none where they are optional", () => {
    expect(returnAddressProblem([], { optional: true })).toBeUndefined()
    expect(returnAddressProblem(["nonsense"], { optional: true })).toMatch(/full address/)
  })

  it("keeps the sign-out notice on the host of a return address", () => {
    const returns = ["https://a.example.com:8443/cb", "http://localhost:3000/cb"]
    expect(noticeAddressProblem("", returns)).toBeUndefined()
    expect(noticeAddressProblem("https://a.example.com:8443/out", returns)).toBeUndefined()
    expect(noticeAddressProblem("https://a.example.com/out", returns)).toMatch(/same host/)
    expect(noticeAddressProblem("https://evil.example.net/out", [...returns, "nonsense"])).toMatch(/same host/)
    expect(noticeAddressProblem("http://localhost:3000/out", returns)).toMatch(/https/)
    expect(noticeAddressProblem("https://me:pw@a.example.com:8443/out", returns)).toMatch(/password/)
    expect(noticeAddressProblem("nonsense", returns)).toMatch(/full address/)
  })

  it("says why a notice was not delivered", () => {
    expect(noticeFailureText({ http_status: 500, retrying: true })).toBe("The last sign-out notice was not delivered: the app answered 500. It will be tried again.")
    expect(noticeFailureText({ http_status: null, retrying: false })).toBe("The last sign-out notice was not delivered: the app did not answer.")
  })
})
