import { describe, expect, it } from "vitest"
import { addressesIn, returnAddressProblem } from "./return-addresses"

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
})
