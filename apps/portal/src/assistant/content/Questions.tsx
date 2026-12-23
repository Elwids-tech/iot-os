import { useState } from "react"
import type { AssistantAnswer, AssistantQuestion } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Badge } from "@iot-os/ui/components/badge"
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
  CardFooter,
} from "@iot-os/ui/components/card"
import { Field, FieldGroup, FieldLabel } from "@iot-os/ui/components/field"
import { Textarea } from "@iot-os/ui/components/textarea"
import { Choice } from "../../components/forms"

/** What the assistant needs to know before it goes on, answered on one card. */
export function Questions({
  questions,
  busy,
  onAnswer,
}: {
  questions: AssistantQuestion[]
  busy: boolean
  onAnswer: (answers: AssistantAnswer[]) => Promise<void>
}) {
  const [answers, setAnswers] = useState<Record<string, string>>({})
  return (
    <Card>
      <CardHeader>
        <CardTitle>A few details</CardTitle>
        <CardDescription>
          Answer what you know. “I don’t know yet” keeps uncertainty visible.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <FieldGroup>
          {questions.map((question) => (
            <Field key={question.id}>
              <FieldLabel htmlFor={`question-${question.id}`}>
                {question.prompt}{" "}
                <Badge variant="outline">
                  {question.required ? "Required" : "Optional"}
                </Badge>
              </FieldLabel>
              {question.options.length > 0 && (
                <Choice
                  label="Suggested answer"
                  value={
                    question.options.includes(answers[question.id])
                      ? answers[question.id]
                      : ""
                  }
                  options={[
                    { value: "", label: "Choose or type below" },
                    ...question.options.map((value) => ({
                      value,
                      label: value,
                    })),
                  ]}
                  onChange={(value) =>
                    setAnswers((current) => ({
                      ...current,
                      [question.id]: value,
                    }))
                  }
                />
              )}
              <Textarea
                id={`question-${question.id}`}
                value={answers[question.id] ?? ""}
                maxLength={1000}
                rows={2}
                onChange={(event) =>
                  setAnswers((current) => ({
                    ...current,
                    [question.id]: event.target.value,
                  }))
                }
                disabled={busy}
              />
              <div className="flex flex-wrap gap-2">
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={busy}
                  onClick={() =>
                    setAnswers((current) => ({
                      ...current,
                      [question.id]: "I don’t know yet",
                    }))
                  }
                >
                  I don’t know yet
                </Button>
                {!question.required && (
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy}
                    onClick={() =>
                      setAnswers((current) => ({
                        ...current,
                        [question.id]: "Skip for now",
                      }))
                    }
                  >
                    Skip for now
                  </Button>
                )}
              </div>
            </Field>
          ))}
        </FieldGroup>
      </CardContent>
      <CardFooter>
        {/* Only required questions hold the card; an unanswered optional one is sent as skipped. */}
        <Button
          disabled={
            busy ||
            questions.some(
              (question) => question.required && !answers[question.id]?.trim(),
            )
          }
          onClick={() =>
            void onAnswer(
              questions.map((question) => ({
                id: question.id,
                answer: answers[question.id]?.trim() || "Skip for now",
              })),
            )
          }
        >
          Continue with these answers
        </Button>
      </CardFooter>
    </Card>
  )
}
