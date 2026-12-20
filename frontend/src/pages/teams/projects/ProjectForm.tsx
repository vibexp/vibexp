import { zodResolver } from '@hookform/resolvers/zod'
import { forwardRef, useEffect, useImperativeHandle, useRef } from 'react'
import { useForm } from 'react-hook-form'
import { z } from 'zod'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import type {
  CreateProjectRequest,
  Project,
  UpdateProjectRequest,
} from '@/services/projectService'

// Create rules mirror the server's (ProjectService.CreateProject, #1700):
// slug 1-100 chars in hyphen-separated lowercase groups, http(s) URLs. Edit
// keeps the looser slug rule because existing projects may carry slugs that
// predate it, and they must stay editable.
const CREATE_SLUG_PATTERN = /^[a-z0-9]+(?:-[a-z0-9]+)*$/
const LEGACY_SLUG_PATTERN = /^[a-z0-9-]+$/
const URL_MAX = 500

const optionalUrl = (protocol?: RegExp) =>
  z
    .url({ protocol, error: 'Must be a valid http(s) URL' })
    .trim()
    .max(URL_MAX)
    .optional()
    .or(z.literal(''))

export function projectFormSchema(isCreate: boolean) {
  const slug = z.string().trim().min(1, 'Slug is required')
  return z.object({
    name: z.string().trim().min(1, 'Name is required').max(255),
    slug: isCreate
      ? slug
          .max(100)
          .regex(
            CREATE_SLUG_PATTERN,
            'Lowercase letters and numbers, separated by single dashes'
          )
      : slug
          .max(255)
          .regex(
            LEGACY_SLUG_PATTERN,
            'Lowercase letters, numbers, and dashes only'
          ),
    description: z.string().max(1000).optional(),
    git_url: optionalUrl(isCreate ? /^https?$/ : undefined),
    homepage: optionalUrl(isCreate ? /^https?$/ : undefined),
  })
}

export type ProjectFormValues = z.infer<ReturnType<typeof projectFormSchema>>

export interface ProjectFormHandle {
  submit: () => void
}

interface ProjectFormProps {
  project?: Project
  onSubmit: (data: CreateProjectRequest | UpdateProjectRequest) => Promise<void>
  isLoading?: boolean
}

export const ProjectForm = forwardRef<ProjectFormHandle, ProjectFormProps>(
  function ProjectForm({ project, onSubmit, isLoading = false }, ref) {
    const formElRef = useRef<HTMLFormElement>(null)

    const form = useForm<ProjectFormValues>({
      resolver: zodResolver(projectFormSchema(!project)),
      defaultValues: {
        name: project?.name ?? '',
        slug: project?.slug ?? '',
        description: project?.description ?? '',
        git_url: project?.git_url ?? '',
        homepage: project?.homepage ?? '',
      },
    })

    useEffect(() => {
      if (project) {
        form.reset({
          name: project.name,
          slug: project.slug,
          description: project.description,
          git_url: project.git_url,
          homepage: project.homepage,
        })
      }
    }, [project, form])

    useImperativeHandle(ref, () => ({
      submit() {
        formElRef.current?.requestSubmit()
      },
    }))

    const handleSubmit = form.handleSubmit(async values => {
      await onSubmit({
        name: values.name.trim(),
        slug: values.slug.trim(),
        description: values.description?.trim() ?? '',
        git_url: values.git_url?.trim() ?? '',
        homepage: values.homepage?.trim() ?? '',
      })
    })

    return (
      <Form {...form}>
        <form
          ref={formElRef}
          onSubmit={event => {
            void handleSubmit(event)
          }}
          className="max-w-2xl space-y-4"
        >
          <FormField
            control={form.control}
            name="name"
            render={({ field }) => (
              <FormItem>
                <FormLabel>Name</FormLabel>
                <FormControl>
                  <Input {...field} disabled={isLoading} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name="slug"
            render={({ field }) => (
              <FormItem>
                <FormLabel>Slug</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    disabled={isLoading || !!project}
                    placeholder="my-project"
                  />
                </FormControl>
                <FormDescription>
                  Identifier used in URLs. Cannot be changed after creation.
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name="description"
            render={({ field }) => (
              <FormItem>
                <FormLabel>Description</FormLabel>
                <FormControl>
                  <Textarea
                    {...field}
                    disabled={isLoading}
                    rows={3}
                    placeholder="Short description (optional)"
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name="git_url"
            render={({ field }) => (
              <FormItem>
                <FormLabel>Git URL</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    disabled={isLoading}
                    placeholder="https://github.com/user/repo"
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name="homepage"
            render={({ field }) => (
              <FormItem>
                <FormLabel>Homepage</FormLabel>
                <FormControl>
                  <Input
                    {...field}
                    disabled={isLoading}
                    placeholder="https://example.com"
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
        </form>
      </Form>
    )
  }
)
