"use client"

import { useEffect, useId, useState } from "react"
import { CheckIcon, PlusIcon } from "lucide-react"
import { Button } from "@iot-os/ui/components/button"
import { cn } from "@iot-os/ui/lib/utils"
import {
  PickerAddon,
  pickerTriggerClassName,
} from "@iot-os/ui/components/select"
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
} from "@iot-os/ui/components/command"
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from "@iot-os/ui/components/field"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@iot-os/ui/components/popover"

type Option = {
  value: string
  label: string
  /** Marks the option beside its label. */
  icon?: React.ReactNode
  /** A quieter line under the label. A multi-select's search finds it too. */
  description?: string
  /** Multi-select: more words search finds it by. */
  keywords?: string
}

/** Finds an option when each word typed is somewhere in its texts. */
const everyWord = (_: string, search: string, texts: string[] = []) => {
  const text = texts.join(" ").toLowerCase()
  return search.toLowerCase().split(/\s+/).every((word) => text.includes(word)) ? 1 : 0
}

/** A single picker with server-side search and bounded result pages. */
export function SearchableSelect({
  label,
  value,
  options,
  onChange,
  search,
  onSearchChange,
  loading = false,
  disabled,
  help,
  selectedLabel,
  placeholder = "Choose an option",
  emptyText = "No matches found.",
  page = 1,
  hasNextPage = false,
  onPageChange,
  labelHidden = false,
  optional = false,
  className,
  error,
  onCreate,
  createLabel = (text) => `Create “${text}”`,
}: {
  label: string
  value: string
  options: Option[]
  onChange: (value: string) => void
  search: string
  onSearchChange: (search: string) => void
  /** The list is being read; set it in the same render as the search or page that asks. */
  loading?: boolean
  disabled?: boolean
  help?: string
  selectedLabel?: string
  placeholder?: string
  emptyText?: string
  page?: number
  hasNextPage?: boolean
  onPageChange?: (page: number) => void
  /** Filter bars keep the label for screen readers only. */
  labelHidden?: boolean
  optional?: boolean
  className?: string
  /** A validation message shown under the help text; also marks the trigger invalid. */
  error?: React.ReactNode
  /** Offers to create the typed text when no option has that label. */
  onCreate?: (text: string) => void
  createLabel?: (text: string) => string
}) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const [remembered, setRemembered] = useState<Record<string, string>>({})
  const selected = options.find((option) => option.value === value)
  useEffect(() => {
    if (selected)
      setRemembered((current) => ({
        ...current,
        [selected.value]: selected.label,
      }))
  }, [selected?.value, selected?.label])
  const displayLabel =
    selectedLabel ?? selected?.label ?? remembered[value] ?? placeholder
  // The same list read again, after a reconnect say, keeps its options on screen: only
  // another search or page replaces them with the loading line.
  const asked = `${page}:${search}`
  const [answered, setAnswered] = useState<string>()
  useEffect(() => {
    if (!loading) setAnswered(asked)
  }, [loading, asked])
  const waiting = loading && (answered !== asked || options.length === 0)
  const visibleOptions = options.filter(
    (option) => option.value !== "" || !search,
  )
  const typed = search.trim()
  const creatable =
    onCreate &&
    typed &&
    !options.some((option) => option.label.trim().toLowerCase() === typed.toLowerCase())
  const describedBy =
    [help && id + "-help", error && id + "-error"].filter(Boolean).join(" ") ||
    undefined
  return (
    <Field data-disabled={disabled} data-invalid={Boolean(error)} className={className}>
      <FieldLabel htmlFor={id} optional={optional} className={labelHidden ? "sr-only" : undefined}>
        {label}
      </FieldLabel>
      <Popover
        open={open && !disabled}
        onOpenChange={(next) => {
          setOpen(next)
          if (!next) onSearchChange("")
        }}
      >
        <PopoverTrigger asChild>
          <button
            id={id}
            type="button"
            role="combobox"
            data-slot="searchable-select-trigger"
            data-size="default"
            data-placeholder={displayLabel === placeholder ? "" : undefined}
            aria-expanded={open && !disabled}
            aria-invalid={Boolean(error) || undefined}
            aria-describedby={describedBy}
            disabled={disabled}
            className={cn(pickerTriggerClassName, "w-full min-w-0")}
            onKeyDown={(event) => {
              if (event.key === "ArrowDown" || event.key === "ArrowUp") {
                event.preventDefault()
                setOpen(true)
              }
            }}
          >
            <span className="flex min-w-0 items-center gap-2">
              {selected?.icon}
              <span className="truncate">{displayLabel}</span>
            </span>
            <PickerAddon />
          </button>
        </PopoverTrigger>
        <PopoverContent
          align="start"
          className="w-[var(--radix-popover-trigger-width)] min-w-64 max-w-[calc(100vw-2rem)] p-0 max-md:min-w-0"
          aria-label={label}
        >
          <Command shouldFilter={false} defaultValue={value || "__empty"}>
            <CommandInput
              aria-label={"Search " + label.toLowerCase()}
              placeholder={"Search " + label.toLowerCase() + "…"}
              value={search}
              onValueChange={onSearchChange}
            />
            <CommandList aria-label={label} aria-busy={loading}>
              {waiting ? (
                <p role="status" className="p-3 text-sm text-muted-foreground">
                  Loading options…
                </p>
              ) : (
                <>
                  {visibleOptions.length === 0 ? (
                    creatable ? null : (
                      <CommandGroup>
                        <CommandItem disabled value="__no-results">
                          {emptyText}
                        </CommandItem>
                      </CommandGroup>
                    )
                  ) : (
                    <CommandGroup>
                      {visibleOptions.map((option) => (
                        <CommandItem
                          key={option.value}
                          value={option.value || "__empty"}
                          data-checked={value === option.value}
                          onSelect={() => {
                            setRemembered((current) => ({
                              ...current,
                              [option.value]: option.label,
                            }))
                            if (option.value !== value) onChange(option.value)
                            setOpen(false)
                            onSearchChange("")
                          }}
                        >
                          {option.icon}
                          <span className="flex min-w-0 flex-col">
                            <span className="break-words">{option.label}</span>
                            {option.description && (
                              <span className="text-meta break-words text-muted-foreground">{option.description}</span>
                            )}
                          </span>
                        </CommandItem>
                      ))}
                    </CommandGroup>
                  )}
                  {creatable && (
                    <>
                      {visibleOptions.length > 0 && <CommandSeparator />}
                      <CommandGroup>
                        <CommandItem
                          value="__create"
                          onSelect={() => {
                            onCreate(typed)
                            setOpen(false)
                            onSearchChange("")
                          }}
                        >
                          <PlusIcon />
                          <span className="min-w-0 break-words">{createLabel(typed)}</span>
                        </CommandItem>
                      </CommandGroup>
                    </>
                  )}
                </>
              )}
            </CommandList>
          </Command>
          {onPageChange && (page > 1 || hasNextPage) && (
            <div className="flex items-center justify-between gap-2 border-t p-2">
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={loading || page <= 1}
                aria-label={"Previous " + label.toLowerCase() + " options"}
                onClick={() => onPageChange(page - 1)}
              >
                Previous
              </Button>
              <span className="text-xs text-muted-foreground" role="status">
                Page {page}
              </span>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={loading || !hasNextPage}
                aria-label={"Next " + label.toLowerCase() + " options"}
                onClick={() => onPageChange(page + 1)}
              >
                Next
              </Button>
            </div>
          )}
        </PopoverContent>
      </Popover>
      {help && <FieldDescription id={id + "-help"}>{help}</FieldDescription>}
      {error && <FieldError id={id + "-error"}>{error}</FieldError>}
    </Field>
  )
}

/** A bounded multi-picker with search inside the selector. */
export function SearchableMultiSelect({
  label,
  values,
  options,
  onChange,
  maximum = 100,
  help,
  disabled,
  placeholder = "Choose options",
  emptyText = "No matches found.",
  showNames = false,
  labelHidden = false,
  optional = false,
  className,
  error,
}: {
  label: string
  values: string[]
  options: Option[]
  onChange: (values: string[]) => void
  maximum?: number
  help?: string
  disabled?: boolean
  placeholder?: string
  emptyText?: string
  /** Names what is chosen on the closed picker, instead of how many. */
  showNames?: boolean
  labelHidden?: boolean
  optional?: boolean
  className?: string
  error?: React.ReactNode
}) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const selected = new Set(values)
  const names = showNames ? values.flatMap((value) => options.find((option) => option.value === value)?.label ?? []) : []
  const display = names.length ? names.join(", ") : values.length ? `${values.length} selected` : placeholder
  const describedBy =
    [help && id + "-help", error && id + "-error"].filter(Boolean).join(" ") ||
    undefined
  return (
    <Field data-disabled={disabled} data-invalid={Boolean(error)} className={className}>
      <FieldLabel htmlFor={id} optional={optional} className={labelHidden ? "sr-only" : undefined}>
        {label}
      </FieldLabel>
      <Popover open={open && !disabled} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <button
            id={id}
            type="button"
            role="combobox"
            data-slot="searchable-select-trigger"
            data-size="default"
            data-placeholder={values.length ? undefined : ""}
            aria-expanded={open && !disabled}
            aria-invalid={Boolean(error) || undefined}
            aria-describedby={describedBy}
            disabled={disabled}
            className={cn(pickerTriggerClassName, "w-full min-w-0")}
          >
            <span className="truncate">{display}</span>
            <PickerAddon />
          </button>
        </PopoverTrigger>
        <PopoverContent align="start" className="w-[var(--radix-popover-trigger-width)] min-w-72 max-w-[calc(100vw-2rem)] p-0 max-md:min-w-0" aria-label={label}>
          <Command filter={everyWord}>
            <CommandInput aria-label={`Search ${label.toLowerCase()}`} placeholder={`Search ${label.toLowerCase()}…`} />
            <CommandList label={label}>
              <CommandEmpty>{emptyText}</CommandEmpty>
              <CommandGroup>
                {options.map((option) => {
                  const checked = selected.has(option.value)
                  const blocked = !checked && values.length >= maximum
                  return (
                    <CommandItem
                      key={option.value}
                      value={option.value}
                      keywords={[option.label, option.description ?? "", option.keywords ?? ""]}
                      disabled={blocked}
                      aria-checked={checked}
                      onSelect={() => onChange(checked ? values.filter((value) => value !== option.value) : [...values, option.value])}
                    >
                      <CheckIcon className={checked ? "opacity-100" : "opacity-0"} />
                      <span className="flex min-w-0 flex-col">
                        <span className="break-words">{option.label}</span>
                        {option.description && <span className="text-meta break-words text-muted-foreground">{option.description}</span>}
                      </span>
                    </CommandItem>
                  )
                })}
              </CommandGroup>
            </CommandList>
          </Command>
          <div className="border-t p-2 text-xs text-muted-foreground">{values.length} of {maximum} selected</div>
        </PopoverContent>
      </Popover>
      {help && <FieldDescription id={id + "-help"}>{help}</FieldDescription>}
      {error && <FieldError id={id + "-error"}>{error}</FieldError>}
    </Field>
  )
}
