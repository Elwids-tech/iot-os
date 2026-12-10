<?php

declare(strict_types=1);

namespace App\Domain\SignUp\Http\Requests;

use Illuminate\Contracts\Validation\Validator;
use Illuminate\Foundation\Http\FormRequest;
use Illuminate\Http\Exceptions\HttpResponseException;

/** A request for access from the public site's form. */
final class StoreAccessRequestRequest extends FormRequest
{
    public function authorize(): bool
    {
        return true;
    }

    /** @return array<string, list<string>> */
    public function rules(): array
    {
        return [
            'name' => ['required', 'string', 'max:120'],
            'email' => ['required', 'string', 'email', 'max:190'],
            'company' => ['nullable', 'string', 'max:160'],
            'phone' => ['nullable', 'string', 'max:40'],
            'message' => ['nullable', 'string', 'max:2000'],
            // Hidden on the form: only a bot fills it.
            'website' => ['nullable', 'string', 'max:500'],
        ];
    }

    /** A browser posting the form goes back to the site with `?error=1`. */
    protected function failedValidation(Validator $validator): void
    {
        $return = (string) config('access_requests.return_url');
        if (! $this->expectsJson() && $return !== '') {
            throw new HttpResponseException(redirect()->away($return.(str_contains($return, '?') ? '&' : '?').'error=1', 303));
        }

        parent::failedValidation($validator);
    }
}
